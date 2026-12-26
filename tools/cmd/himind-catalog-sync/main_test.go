package main

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	catalogtool "github.com/MrBaoquan/himind-extensions/tooling/catalog"
	"github.com/MrBaoquan/himind-extensions/tooling/distribution"
)

// source_tree 必须指向「扩展源码目录」的树，而不是提交的根树：发布侧用同一个
// 口径判断「Release 已存在但源码变了」，两者不一致会让索引失去比对价值。
func TestSourceTreeOfPicksSourceDirectory(t *testing.T) {
	const subtree = "96b2cdbff3f942fc63aae94594470ea8da2b7b28"
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/repos/MrBaoquan/himind-extensions/git/trees/91f6f80" {
			t.Errorf("请求路径不符合预期: %s", request.URL.String())
		}
		if request.URL.Query().Get("recursive") != "1" {
			t.Errorf("递归树缺少 recursive=1: %s", request.URL.String())
		}
		payload := map[string]interface{}{
			"truncated": false,
			"tree": []map[string]string{
				{"path": "workflows", "type": "tree", "sha": "root-workflows"},
				{"path": "workflows/tech-radar", "type": "tree", "sha": subtree},
				{"path": "workflows/tech-radar/workflow.json", "type": "blob", "sha": "blob"},
			},
		}
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(payload)
	}))
	defer server.Close()

	client := &client{http: server.Client(), base: server.URL}
	tree, err := client.sourceTreeOf("MrBaoquan/himind-extensions", "91f6f80", "workflows/tech-radar")
	if err != nil {
		t.Fatalf("sourceTreeOf 失败: %v", err)
	}
	if tree != subtree {
		t.Fatalf("source_tree = %s，期望 %s", tree, subtree)
	}
}

func TestSourceTreeOfRejectsMissingDirectory(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		_ = json.NewEncoder(writer).Encode(map[string]interface{}{
			"truncated": false,
			"tree":      []map[string]string{{"path": "workflows", "type": "tree", "sha": "root"}},
		})
	}))
	defer server.Close()

	client := &client{http: server.Client(), base: server.URL}
	_, err := client.sourceTreeOf("MrBaoquan/himind-extensions", "91f6f80", "workflows/tech-radar")
	if err == nil || !strings.Contains(err.Error(), "找不到源码目录") {
		t.Fatalf("期望找不到目录的错误，实际: %v", err)
	}
}

// 能力包记录的是「本仓托管了这些扩展」，只能来自本仓清单。历史实现把官方仓的
// 能力包硬编码进索引构建，任何扩展仓全量重建都会被注入一次，消费侧合并多个来源
// 时就会把同 id 的包判成来源冲突。
func demoPack() catalogtool.FeaturePack {
	return catalogtool.FeaturePack{
		ID:        "com.himind.feature.demo",
		Name:      "演示能力包",
		PluginIDs: []string{"com.himind.plugin.demo"},
		SkillIDs:  []string{"com.himind.skill.demo"},
	}
}

func TestSyncUsesFeaturePacksFromRepositoryManifest(t *testing.T) {
	pack := demoPack()
	synced := runSync(t, []catalogtool.FeaturePack{pack})
	if len(synced.Plugins) != 1 || synced.Plugins[0]["plugin_id"] != pack.PluginIDs[0] ||
		len(synced.Skills) != 1 || synced.Skills[0]["skill_id"] != pack.SkillIDs[0] {
		t.Fatal("正例必须发布能力包声明的插件和技能")
	}
	if len(synced.FeaturePacks) != 1 || synced.FeaturePacks[0].ID != pack.ID {
		t.Fatalf("索引能力包 = %+v，期望只有本仓声明的 %s", synced.FeaturePacks, pack.ID)
	}
}

// 允许尚未发布的源码登记时，已发布成员仍可安装，缺成员的能力包不能进入索引。
func TestSyncExcludesFeaturePackWithUnpublishedMember(t *testing.T) {
	for _, tc := range []struct {
		missing         string
		plugins, skills int
	}{{"plugin", 0, 1}, {"skill", 1, 0}} {
		t.Run(tc.missing, func(t *testing.T) {
			synced := runSyncWithoutRelease(t, []catalogtool.FeaturePack{demoPack()}, tc.missing)
			if len(synced.FeaturePacks) != 0 || len(synced.Plugins) != tc.plugins || len(synced.Skills) != tc.skills || len(synced.Workflows) != 1 {
				t.Fatalf("缺少 %s 发布时的可用项不符: %+v", tc.missing, synced)
			}
		})
	}
}

func TestSyncLeavesFeaturePacksEmptyWhenManifestDeclaresNone(t *testing.T) {
	synced := runSync(t, nil)
	if len(synced.FeaturePacks) != 0 {
		t.Fatalf("未声明能力包的仓不应被注入默认能力包，实际: %+v", synced.FeaturePacks)
	}
}

func TestSyncIgnoresRetiredSkillReleases(t *testing.T) {
	const retired = "com.himind.skill.old-authoring"
	synced := runSync(t, nil, retired)
	if len(synced.Skills) != 0 || len(synced.Workflows) != 1 {
		t.Fatalf("unexpected catalog after skill retirement: %+v", synced)
	}
}

// runSync 起一个假的 GitHub API，跑一次完整索引重建，返回落盘的索引。
func runSync(t *testing.T, declared []catalogtool.FeaturePack, retired ...string) catalogtool.Catalog {
	t.Helper()
	return runSyncWithoutRelease(t, declared, "", retired...)
}

func runSyncWithoutRelease(t *testing.T, declared []catalogtool.FeaturePack, missingKind string, retired ...string) catalogtool.Catalog {
	t.Helper()
	const (
		repository = "MrBaoquan/demo-ext"
		version    = "1.0.0"
		commit     = "abc1234"
		api        = "/repos/" + repository
	)
	entries := []extensionEntry{{Type: "workflow", ID: "com.himind.workflow.demo", Path: "workflows/demo"}}
	if len(declared) > 0 {
		entries = append(entries,
			extensionEntry{Type: "plugin", ID: "com.himind.plugin.demo", Path: "plugins/demo"},
			extensionEntry{Type: "skill", ID: "com.himind.skill.demo", Path: "skills/demo"})
	}
	mux := http.NewServeMux()
	server := httptest.NewServer(mux)
	defer server.Close()
	var items []release
	var tree []map[string]string
	for _, ext := range entries {
		tree = append(tree, map[string]string{"path": ext.Path, "type": "tree", "sha": "tree-" + ext.Type})
		if ext.Type == missingKind {
			continue
		}
		tag, err := distribution.ReleaseTag(ext.Type, ext.ID, version)
		if err != nil {
			t.Fatal(err)
		}
		artifact, err := distribution.ArtifactName(ext.Type, ext.ID, version)
		if err != nil {
			t.Fatal(err)
		}
		manifest, err := json.Marshal(distribution.ReleaseManifest{
			SchemaVersion: distribution.ReleaseManifestSchema, Repository: repository, Tag: tag, Kind: ext.Type,
			ID: ext.ID, Version: version, Channel: "stable", SourceCommit: commit,
			Artifact: distribution.ReleaseArtifact{Name: artifact, SizeBytes: 1024, SHA256: strings.Repeat("a", 64)},
		})
		if err != nil {
			t.Fatal(err)
		}
		name := distribution.ManifestName(ext.ID, version)
		assets := []releaseAsset{{Name: name, Size: int64(len(manifest)), URL: server.URL + "/assets/" + name}}
		mux.HandleFunc("/assets/"+name, func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write(manifest)
		})
		if ext.Type == "workflow" {
			lock := ext.ID + "-" + version + ".extension-lock.json"
			assets = append(assets, releaseAsset{Name: lock, Size: 2, URL: server.URL + "/assets/" + lock})
			mux.HandleFunc("/assets/"+lock, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("{}")) })
		}
		items = append(items, release{TagName: tag, PublishedAt: "2026-09-28T00:00:00Z", Assets: assets})
		source, err := json.Marshal(catalogtool.Manifest{
			ID: ext.ID, Name: "演示 " + ext.Type, Version: version, Author: "HiMind",
			Categories: []string{"demo"}, Description: "演示", ReleaseNotes: "首次发布",
		})
		if err != nil {
			t.Fatal(err)
		}
		mux.HandleFunc(api+"/contents/"+ext.Path+"/"+ext.Type+".json", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("ref") != tag {
				t.Errorf("源码清单的发布标签不匹配: %s", r.URL)
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"encoding": "base64", "content": base64.StdEncoding.EncodeToString(source)})
		})
	}
	for _, id := range retired {
		kind := "skill"
		if strings.Contains(id, "collector") {
			kind = "plugin"
		}
		items = append(items, release{TagName: kind + "/" + id + "@" + version})
	}
	mux.HandleFunc(api+"/releases", func(w http.ResponseWriter, _ *http.Request) { _ = json.NewEncoder(w).Encode(items) })
	mux.HandleFunc(api+"/git/trees/"+commit, func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"truncated": false, "tree": tree})
	})

	config := map[string]interface{}{
		"schema_version":  1,
		"distribution_id": "mrbaoquan/demo-ext",
		"channel":         "stable",
		"catalog_id":      "public",
		"extensions":      entries,
	}
	if declared != nil {
		config["feature_packs"] = declared
	}
	if len(retired) > 0 {
		skills, plugins := []string{}, []string{}
		for _, id := range retired {
			if strings.Contains(id, "collector") {
				plugins = append(plugins, id)
			} else {
				skills = append(skills, id)
			}
		}
		config["retired_skill_ids"] = skills
		config["retired_plugin_ids"] = plugins
	}
	data, err := json.Marshal(config)
	if err != nil {
		t.Fatalf("构造仓库清单失败: %v", err)
	}
	root := t.TempDir()
	extensionsPath := filepath.Join(root, "extensions.json")
	if err := os.WriteFile(extensionsPath, data, 0o644); err != nil {
		t.Fatalf("写仓库清单失败: %v", err)
	}
	catalogPath := filepath.Join(root, ".himind", "catalog.json")
	if err := os.MkdirAll(filepath.Dir(catalogPath), 0o755); err != nil {
		t.Fatalf("建索引目录失败: %v", err)
	}
	if _, err := sync(repository, catalogPath, extensionsPath, "test-token", server.URL, missingKind != ""); err != nil {
		t.Fatalf("索引重建失败: %v", err)
	}
	synced, err := catalogtool.Load(catalogPath)
	if err != nil {
		t.Fatalf("读取重建结果失败: %v", err)
	}
	return *synced
}

func TestSyncIgnoresRetiredCollectorReleases(t *testing.T) {
	synced := runSync(t, nil, "com.himind.work-log-collector")
	if len(synced.Plugins) != 0 || len(synced.Workflows) != 1 {
		t.Fatalf("retired collector returned: %+v", synced)
	}
}
