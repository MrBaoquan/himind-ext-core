package main

import (
	"bytes"
	"compress/zlib"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/MrBaoquan/himind-extensions/internal/productfeedback"
	_ "modernc.org/sqlite"
)

// The small selector is deliberately an array. Older builds decoding a
// workItemsFile must fail closed instead of writing over a migrated library.
const databaseVersion = "work-log.sqlite.v1"

var validStoreName = regexp.MustCompile(`^work-items-[0-9]+\.sqlite$`)

func databaseMarker(data []byte) (string, error) {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || data[0] != '[' {
		return "", nil
	}
	var m []string
	if json.Unmarshal(data, &m) != nil || len(m) != 2 || m[0] != databaseVersion || !validStoreName.MatchString(m[1]) {
		return "", errors.New("工作项存储标记无效，请检查备份")
	}
	return m[1], nil
}

type workSelection struct {
	all, linked bool
	ids         []string
	page        *feedbackInput
	cursor      feedbackPosition
	day         string
}

type storedFeedback struct {
	Message productfeedback.Message `json:"message"`
	Origin  *streamFeedbackOrigin   `json:"origin,omitempty"`
	Reply   *supportReply           `json:"reply,omitempty"`
	Mark    *feedbackDisposition    `json:"mark,omitempty"`
}

// Compress each large message independently. With a separate record per
// origin, paging and a single disposition never decompress the full archive.
const maxCompressedRecord = 8 << 20

type feedbackCodec struct {
	buffer bytes.Buffer
	writer *zlib.Writer
	reader io.ReadCloser
}

func (c *feedbackCodec) encode(value storedFeedback) ([]byte, error) {
	plain, err := json.Marshal(value)
	if err != nil || len(plain) < 384 || len(plain) > maxCompressedRecord {
		return plain, err
	}
	c.buffer.Reset()
	if c.writer == nil {
		c.writer = zlib.NewWriter(&c.buffer)
	} else {
		c.writer.Reset(&c.buffer)
	}
	if _, err = c.writer.Write(plain); err != nil {
		return nil, err
	}
	if err = c.writer.Close(); err != nil {
		return nil, err
	}
	if c.buffer.Len()*100 > len(plain)*85 {
		return plain, nil
	}
	return c.buffer.Bytes(), nil
}

func (c *feedbackCodec) decode(data []byte, row *storedFeedback) error {
	if len(data) == 0 || data[0] == '{' {
		return json.Unmarshal(data, row)
	}
	input := bytes.NewReader(data)
	var err error
	if c.reader == nil {
		c.reader, err = zlib.NewReader(input)
	} else {
		err = c.reader.(zlib.Resetter).Reset(input, nil)
	}
	if err != nil {
		return err
	}
	content, err := io.ReadAll(io.LimitReader(c.reader, maxCompressedRecord+1))
	if err != nil {
		return err
	}
	if len(content) > maxCompressedRecord {
		return errors.New("消息记录超出解压范围")
	}
	if err = c.reader.Close(); err != nil {
		return err
	}
	return json.Unmarshal(content, row)
}

const workSchema = `
CREATE TABLE work_state(singleton INTEGER PRIMARY KEY CHECK(singleton=1), body BLOB NOT NULL);
CREATE TABLE feedback (
 id TEXT PRIMARY KEY, body BLOB NOT NULL, stamp TEXT NOT NULL,
 subscription TEXT NOT NULL, request TEXT NOT NULL,
 candidate INTEGER NOT NULL, wake TEXT NOT NULL, reply INTEGER NOT NULL, history INTEGER NOT NULL
);
CREATE INDEX feedback_page ON feedback(stamp DESC,id);
CREATE INDEX feedback_origin ON feedback(subscription,request) WHERE request<>'';
CREATE INDEX feedback_counts ON feedback(candidate,wake,reply,history);
PRAGMA user_version=1;`

func openWorkDB(root, name string, create bool) (*sql.DB, error) {
	if !validStoreName.MatchString(name) {
		return nil, errors.New("工作项库文件名无效")
	}
	path, err := filepath.Abs(filepath.Join(root, name))
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("独立存储文件缺失，已停止读写，请恢复整库备份")
	}
	path = filepath.ToSlash(path)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	u := url.URL{Scheme: "file", Path: path, RawQuery: "mode=rw&_pragma=busy_timeout(5000)&_pragma=synchronous(FULL)"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if create {
		if _, err = db.Exec(workSchema); err != nil {
			db.Close()
			return nil, err
		}
	} else {
		var version int
		if err = db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 1 {
			db.Close()
			return nil, errors.New("工作项独立存储损坏或版本不兼容")
		}
	}
	return db, nil
}

func workCore(file workItemsFile) workItemsFile {
	file.Feedback.Messages = nil
	file.Feedback.Origins = nil
	file.Feedback.Replies = nil
	file.Feedback.Triage = nil
	return file
}

// The core, task links, per-message decisions and query indexes commit together.
// A partial selection upserts only the records loaded or created by this action.
func saveDatabase(root string, file workItemsFile, replace bool) error {
	db, err := openWorkDB(root, file.database, false)
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if replace {
		if _, err = tx.Exec("DELETE FROM feedback"); err != nil {
			return err
		}
	}
	core, err := json.Marshal(workCore(file))
	if err != nil {
		return err
	}
	if _, err = tx.Exec("INSERT OR REPLACE INTO work_state VALUES(1,?)", core); err != nil {
		return err
	}
	if len(file.Feedback.Messages) == 0 {
		return tx.Commit()
	}
	stmt, err := tx.Prepare(`INSERT INTO feedback(id,body,stamp,subscription,request,candidate,wake,reply,history)
 VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET body=excluded.body,stamp=excluded.stamp,
 subscription=excluded.subscription,request=excluded.request,candidate=excluded.candidate,
 wake=excluded.wake,reply=excluded.reply,history=excluded.history
 WHERE body<>excluded.body OR candidate<>excluded.candidate OR wake<>excluded.wake OR reply<>excluded.reply OR history<>excluded.history`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	linked := feedbackLinks(file.Items)
	inbox := file.Feedback
	var codec feedbackCodec
	for id, msg := range inbox.Messages {
		stored := storedFeedback{Message: msg}
		if o, ok := inbox.Origins[id]; ok {
			stored.Origin = &o
		}
		if r, ok := inbox.Replies[id]; ok {
			stored.Reply = &r
		}
		if m, ok := inbox.Triage[id]; ok {
			stored.Mark = &m
		}
		body, err := codec.encode(stored)
		if err != nil {
			return err
		}
		// Evaluate as of the distant future so snoozed tasks stay eligible.
		// The day predicate is evaluated at query time without a rewrite at midnight.
		row := projectFeedback(inbox, id, linked[id], "9999-12-31")
		wake := ""
		if stored.Mark != nil && stored.Mark.State == "later" && row.Pending {
			wake = stored.Mark.Until
		}
		o := inbox.Origins[id]
		if _, err = stmt.Exec(id, body, normalizedStamp(msg.OccurredAt), o.SubscriptionID, o.RequestID, row.Pending, wake, row.NeedsReply, historyCandidate(row)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func readDatabase(root, name string, sel workSelection) (workItemsFile, error) {
	var file workItemsFile
	db, err := openWorkDB(root, name, false)
	if err != nil {
		return file, err
	}
	defer db.Close()
	tx, err := db.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return file, err
	}
	defer tx.Rollback()
	var core []byte
	if err = tx.QueryRow("SELECT body FROM work_state WHERE singleton=1").Scan(&core); err != nil {
		return file, err
	}
	if err = json.Unmarshal(core, &file); err != nil {
		return file, err
	}
	file.database = name
	migrateWorkItemsFile(&file)
	if sel.linked {
		for _, item := range file.Items {
			sel.ids = append(sel.ids, item.FeedbackIDs...)
		}
	}
	if sel.page != nil {
		if err = selectPage(tx, &file, &sel); err != nil {
			return file, err
		}
	}
	if !sel.all && len(sel.ids) == 0 {
		return file, nil
	}
	query := "SELECT id,body FROM feedback"
	var params []any
	if !sel.all {
		ids, err := json.Marshal(sel.ids)
		if err != nil {
			return file, err
		}
		query += " WHERE id IN (SELECT value FROM json_each(?))"
		params = append(params, string(ids))
	}
	rows, err := tx.Query(query, params...)
	if err != nil {
		return file, err
	}
	defer rows.Close()
	inbox := &file.Feedback
	inbox.Messages = map[string]productfeedback.Message{}
	inbox.Origins = map[string]streamFeedbackOrigin{}
	inbox.Triage = map[string]feedbackDisposition{}
	inbox.Replies = map[string]supportReply{}
	linked := feedbackLinks(file.Items)
	var codec feedbackCodec
	for rows.Next() {
		var id string
		var data []byte
		var stored storedFeedback
		if err = rows.Scan(&id, &data); err != nil {
			return file, err
		}
		if err = codec.decode(data, &stored); err != nil {
			return file, fmt.Errorf("反馈记录无法解码: %w", err)
		}
		inbox.Messages[id] = stored.Message
		if stored.Origin != nil {
			inbox.Origins[id] = *stored.Origin
		}
		if stored.Reply != nil {
			inbox.Replies[id] = *stored.Reply
		}
		if stored.Mark != nil {
			inbox.Triage[id] = *stored.Mark
		}
		if file.remaining != nil {
			// The common projection will count this subset again after merging live drafts.
			row := projectFeedback(*inbox, id, linked[id], sel.day)
			addFeedbackCounts(file.remaining, row, row.NeedsReply, -1)
		}
	}
	return file, rows.Err()
}

// Fetch at most one extra position to derive the next cursor. Recent Agent
// references are joined separately, including those outside the current page.
func selectPage(tx *sql.Tx, file *workItemsFile, sel *workSelection) error {
	in := sel.page
	if in.View == "sources" {
		return nil
	}
	var total, pending, replies, later, queue, history int
	const aggregate = `SELECT COUNT(*),
 COUNT(*) FILTER(WHERE candidate AND wake<=?1),
 COUNT(*) FILTER(WHERE reply),
 COUNT(*) FILTER(WHERE wake>?1),
 COUNT(*) FILTER(WHERE (candidate AND wake<=?1) OR reply),
 COUNT(*) FILTER(WHERE history AND wake<=?1)
 FROM feedback INDEXED BY feedback_counts`
	if err := tx.QueryRow(aggregate, sel.day).Scan(&total, &pending, &replies, &later, &queue, &history); err != nil {
		return err
	}
	file.remaining = map[string]int{"records": total, "pending": pending, "replies": replies, "later": later, "queue": queue, "history": history}
	if len(in.StreamRefs) > 0 {
		refs, err := json.Marshal(in.StreamRefs)
		if err != nil {
			return err
		}
		rows, err := tx.Query(`SELECT f.id FROM json_each(?) j CROSS JOIN feedback f
   WHERE f.request<>'' AND f.subscription=json_extract(j.value,'$.subscription_id') AND f.request=json_extract(j.value,'$.request_id')`, string(refs))
		if err != nil {
			return err
		}
		for rows.Next() {
			var id string
			if err = rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			sel.ids = append(sel.ids, id)
		}
		if err = rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
	}
	if in.View == "summary" {
		return nil
	}
	if in.View == "references" {
		sel.ids = append(sel.ids, in.FeedbackIDs...)
		return nil
	}
	criteria := map[string]string{
		"pending": "candidate AND wake<=?1", "replies": "reply", "queue": "(candidate AND wake<=?1) OR reply",
		"later": "wake>?1", "records": "1", "history": "history AND wake<=?1",
	}
	cond, ok := criteria[in.View]
	if !ok {
		return errors.New("未知的消息分组")
	}
	q := strings.ToLower(strings.TrimSpace(in.Query))
	limit := in.Limit
	if limit < 1 || limit > 50 {
		limit = 50
	}
	// Drafts can arrive since the original decision. They are excluded from
	// bulk review in the final projection, so reserve enough extra positions.
	if in.View == "history" {
		for _, ref := range in.StreamRefs {
			if ref.Draft {
				limit++
			}
		}
	}
	// Use the same Unicode substring semantics as the JSON reader. For text
	// searches only, stream the matching status group until a page is filled.
	fields := "id"
	if q != "" {
		fields += ",body"
	}
	sqlText := "SELECT " + fields + " FROM feedback INDEXED BY feedback_page WHERE (" + cond + ") AND (?2='' OR stamp<?3 OR (stamp=?3 AND id>?2)) ORDER BY stamp DESC,id"
	if q == "" {
		sqlText += " LIMIT " + fmt.Sprint(limit+1)
	}
	rows, err := tx.Query(sqlText, sel.day, sel.cursor.ID, sel.cursor.Stamp)
	if err != nil {
		return err
	}
	defer rows.Close()
	n := 0
	var codec feedbackCodec
	for rows.Next() {
		var id string
		if q != "" {
			var data []byte
			var row storedFeedback
			if err = rows.Scan(&id, &data); err != nil {
				return err
			}
			if err = codec.decode(data, &row); err != nil {
				return err
			}
			var draft string
			if row.Reply != nil {
				draft = row.Reply.ChatDraft
			}
			if !feedbackSearch(row.Message, file.Feedback.Sources, draft, q) {
				continue
			}
		} else if err = rows.Scan(&id); err != nil {
			return err
		}
		sel.ids = append(sel.ids, id)
		n++
		if n > limit {
			break
		}
	}
	return rows.Err()
}

func workStorageSize(root string, file workItemsFile) int64 {
	path := workItemsPath(root)
	if file.database != "" {
		path = filepath.Join(root, file.database)
	}
	if info, err := os.Stat(path); err == nil {
		return info.Size()
	}
	return 0
}
