package mediadownload

import (
	"context"
	"os"
	"testing"
)

func TestPlaylistRouting(t *testing.T) {
	for _, bad := range []JobStartInput{{}, {Playlist: true}, {Playlist: true, MaxItems: maxMaxItems + 1}} {
		if validatePlaylist(bad) == nil {
			t.Fatal(bad)
		}
	}
	if err := validatePlaylist(JobStartInput{Playlist: true, MaxItems: 3}); err != nil {
		t.Fatal(err)
	}
}
func TestPlaylistProgressCancelRetryAndHistory(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HIMIND_PLUGIN_DATA_ROOT", root)
	r := JobRecord{ID: "pl001", Status: "running", Playlist: true, MaxItems: 4, URL: "https://example.invalid/list", WorkspaceRoot: root, DestDir: root}
	if err := saveJob(&r); err != nil {
		t.Fatal(err)
	}
	w := jobProgressWriter{jobID: r.ID}
	for _, line := range []string{"download:10%|1MiB/s|00:01|10|100|1|12\n", "download:50%|1MiB/s|00:01|50|100|2|12\n"} {
		_, _ = w.Write([]byte(line))
	}
	job, err := getJobStatus(r.ID)
	if err != nil || job.PlaylistIndex != 2 || job.PlaylistCount != 4 || job.Progress != 50 {
		t.Fatal(job, err)
	}
	cancel, err := cancelJob(r.ID)
	flag, _ := jobCancelPath(r.ID)
	if _, e := os.Stat(flag); err != nil || e != nil || cancel["status"] != "canceling" {
		t.Fatal(err, e)
	}
	for _, playlist := range []bool{true, false} {
		r.Status = "failed"
		r.Playlist = playlist
		if err := saveJob(&r); err != nil {
			t.Fatal(err)
		}
		got, err := retryRecordedJob(context.Background(), r.ID, func(_ context.Context, in JobStartInput) (map[string]any, error) {
			if in.Playlist != playlist || in.DestDir != root || in.URL != r.URL || !in.Overwrite {
				t.Fatal(in)
			}
			return map[string]any{"job_id": "test"}, nil
		})
		if err != nil || got["source_job_id"] != r.ID {
			t.Fatal(got, err)
		}
	}
}
