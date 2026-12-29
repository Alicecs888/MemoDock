package backend

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestAgentCLIAccess(t *testing.T) {
	store := newStoreFixture(t)
	setFixtureHome(t, t.TempDir())
	t.Setenv("MEMODOCK_DATA_DIR", store.Dir)
	t.Chdir(t.TempDir())
	t.Setenv("MEMODOCK_TOKEN", "")
	check := func(want int, args ...string) {
		t.Helper()
		var output, problems bytes.Buffer
		code := AgentCLI(args, strings.NewReader("{}"), &output, &problems)
		if code != want || (code != 0 && (output.Len() != 0 || !json.Valid(problems.Bytes()))) {
			t.Fatalf("%v: %d %s", args, code, problems.String())
		}
	}
	check(0, "help")
	check(0, "version")
	check(1, "status")
	check(1, "context")
	check(1, "memory", "propose", "--stdin")
	if err := (CLIInstallation{Executable: filepath.Join(store.Dir, "MemoDock")}).Save(store.Dir); err != nil {
		t.Fatal(err)
	}
	check(0, "status")
	if _, err := store.SaveConfig(M{"requirePairingToken": true}); err != nil {
		t.Fatal(err)
	}
	check(1, "status")
	if _, err := os.Stat(filepath.Join(store.Dir, "auth-token")); !os.IsNotExist(err) {
		t.Fatal("CLI created a token")
	}
	credential, err := tokenFor(store.Dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("MEMODOCK_TOKEN", "invalid")
	check(1, "status")
	t.Setenv("MEMODOCK_TOKEN", credential)
	check(0, "status")
	if err := (CLIInstallation{}).Save(store.Dir); err != nil {
		t.Fatal(err)
	}
	check(1, "status")

	t.Run("revoked_during_write_wait", func(t *testing.T) {
		s := newStoreFixture(t)
		project := t.TempDir()
		id := projectDialog(t, s, project, "waiting", M{"role": "user", "content": "Use SQLite"})
		input := M{"conversationId": id, "seq": float64(0), "kind": "rule", "summary": "Use SQLite"}
		cli, err := OpenStore(s.Dir)
		if err != nil {
			t.Fatal(err)
		}
		defer cli.Close()
		for _, strict := range []bool{false, true} {
			if err := (CLIInstallation{Executable: filepath.Join(s.Dir, "MemoDock")}).Save(s.Dir); err != nil {
				t.Fatal(err)
			}
			if err := checkAgentAccess(s.Dir); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			err = s.Transaction(func(tx *Store) error {
				go func() {
					_, err := cli.agentProposal(t.Context(), project, input)
					done <- err
				}()
				// 当前连接持有写锁，另一连接拿到互斥锁后只能等待。此时再关闭CLI或要求严格配对。
				deadline := time.Now().Add(5 * time.Second)
				for cli.conn.mu.TryLock() {
					cli.conn.mu.Unlock()
					if time.Now().After(deadline) {
						t.Fatal("提案未进入写入等待")
					}
					runtime.Gosched()
				}
				if strict {
					_, err := tx.SaveConfig(M{"requirePairingToken": true})
					return err
				}
				return (CLIInstallation{}).Save(s.Dir)
			})
			if err != nil {
				t.Fatal(err)
			}
			want := "Enable CLI"
			if strict {
				want = "MEMODOCK_TOKEN"
			}
			if err = <-done; err == nil || !strings.Contains(err.Error(), want) {
				t.Fatal("写锁等待期间撤权未生效", err)
			}
			if row, err := s.One("SELECT 1 FROM relay_proposals LIMIT 1"); err != nil || row != nil {
				t.Fatal("撤权后仍写入了提案", row, err)
			}
		}
	})
}

func TestAgentCLI(t *testing.T) {
	store := newStoreFixture(t)
	setFixtureHome(t, t.TempDir())
	t.Setenv("MEMODOCK_DATA_DIR", store.Dir)
	if err := (CLIInstallation{Executable: filepath.Join(store.Dir, "MemoDock")}).Save(store.Dir); err != nil {
		t.Fatal(err)
	}
	project, other := t.TempDir(), t.TempDir()
	t.Chdir(project)
	id := projectDialog(t, store, project, "local", M{"role": "user", "content": "本项目使用 SQLite。", "thinking": "private-thought"}, M{"role": "assistant", "content": "password: hidden-example"}, M{"role": "user", "content": "Check indexing"})
	foreign := projectDialog(t, store, other, "foreign", M{"role": "user", "content": "SQLite VioletLake"})
	run := func(want int, input string, args ...string) string {
		t.Helper()
		var out, stderr bytes.Buffer
		code := AgentCLI(args, strings.NewReader(input), &out, &stderr)
		if code != want || (code == 0 && stderr.Len() != 0) || (code != 0 && (out.Len() != 0 || !json.Valid(stderr.Bytes()))) {
			t.Fatalf("%v: exit %d, out=%s err=%s", args, code, out.String(), stderr.String())
		}
		for _, secret := range []string{"VioletLake", "hidden-example", "private-thought", foreign} {
			if strings.Contains(out.String(), secret) {
				t.Fatalf("%v returned private data", args)
			}
		}
		return out.String()
	}
	read := func(args ...string) M {
		t.Helper()
		var result M
		raw := run(0, "", args...)
		if json.Unmarshal([]byte(raw), &result) != nil || result["ok"] != true {
			t.Fatal(raw)
		}
		return obj(result["data"])
	}
	if read("doctor")["readable"] != true || integer(read("status")["conversations"]) != 1 {
		t.Fatal("project diagnostics")
	}
	if len(maps(read("session", "list")["items"])) != 1 || len(maps(read("session", "list", "--offset", "1")["items"])) != 0 {
		t.Fatal("session pagination")
	}
	if len(maps(read("session", "get", id)["messages"])) != 2 {
		t.Fatal("session redaction")
	}
	if page := maps(read("session", "messages", id, "--last", "1")["messages"]); len(page) != 1 || integer(page[0]["seq"]) != 2 {
		t.Fatal(page)
	}
	if hits := maps(read("search", "SQLite", "--source", "codex", "--limit", "1", "--json")["items"]); len(hits) != 1 || hits[0]["conversationId"] != id {
		t.Fatal(hits)
	}
	if len(maps(read("search", "SQLite", "--source", "claude_code")["items"])) != 0 {
		t.Fatal("wrong platform")
	}
	run(1, "", "session", "get", foreign)
	run(1, "", "session", "messages", foreign)
	for _, args := range [][]string{{"unknown"}, {"context", "--project", "relative"}, {"search", "SQLite", "--limit", "13"}, {"session", "list", "--limit", "0"}, {"memory", "propose"}, {"changes"}, {"context", "--all"}} {
		run(2, "", args...)
	}
	full := run(0, "", "context")
	var snapshot struct{ Data ProjectContext }
	if json.Unmarshal([]byte(full), &snapshot) != nil || len(snapshot.Data.Items) == 0 || snapshot.Data.Cursor == "" {
		t.Fatal(full)
	}
	if read("changes", snapshot.Data.Cursor)["changed"] != false {
		t.Fatal("unexpected delta")
	}
	run(1, "", "changes", snapshot.Data.Cursor, "--project", other)
	if read("source", snapshot.Data.Items[0].ID)["conversationId"] != id {
		t.Fatal("wrong source")
	}
	limited := run(0, "", "context", "--max-tokens", strconv.Itoa(len(full)-1))
	if len(limited) >= len(full) || !json.Valid([]byte(limited)) || !strings.Contains(limited, `"cursor":""`) {
		t.Fatal(limited)
	}
	run(1, "", "context", "--max-tokens", "1")
	if !strings.Contains(run(0, "", "prompt"), "SQLite") {
		t.Fatal("empty handoff")
	}
	hook := M{"hook_event_name": "SessionStart", "cwd": project}
	if !strings.Contains(run(0, jsonText(hook), "hook"), "additionalContext") {
		t.Fatal("invalid hook")
	}
	hook["cwd"] = other
	run(2, jsonText(hook), "hook")
	proposal := M{"conversationId": foreign, "seq": 0, "kind": "rule", "summary": "Use SQLite"}
	run(1, jsonText(proposal), "memory", "propose", "--stdin")
	proposal["conversationId"] = id
	if !strings.Contains(run(0, jsonText(proposal), "memory", "propose", "--stdin"), "pending") {
		t.Fatal("not pending")
	}
	delta := read("changes", snapshot.Data.Cursor)
	if delta["changed"] != true || integer(delta["proposals"]) != 1 || len(maps(read("memory", "list")["memories"])) != 0 || len(maps(read("memory", "search", "SQLite")["memories"])) != 0 {
		t.Fatal(delta)
	}
}

func TestAgentCLIVisibleResults(t *testing.T) {
	s := newStoreFixture(t)
	setFixtureHome(t, t.TempDir())
	t.Setenv("MEMODOCK_DATA_DIR", s.Dir)
	project := t.TempDir()
	t.Chdir(project)
	if err := (CLIInstallation{Executable: filepath.Join(s.Dir, "MemoDock")}).Save(s.Dir); err != nil {
		t.Fatal(err)
	}
	body := []M{
		{"role": "user", "content": "Atlas agreed", "createdAt": "2026-01-01T00:00:00Z"},
		{"role": "assistant", "content": "Atlas RÉSUMÉ and --project flag", "createdAt": "2026-01-02T00:00:00Z"},
	}
	for range 26 {
		body = append(body, M{"role": "assistant", "content": "\x60\x60\x60\nAtlas\n\x60\x60\x60"})
	}
	id := projectDialog(t, s, project, "atlas", body...)
	if _, err := s.Upsert(M{"workspaceCwd": project, "platform": "claude_code", "externalId": "other-platform", "messages": []M{{"role": "user", "content": "Atlas second"}}}); err != nil {
		t.Fatal(err)
	}
	read := func(args ...string) M {
		t.Helper()
		var out, stderr bytes.Buffer
		var v struct{ Data M }
		if AgentCLI(args, strings.NewReader(""), &out, &stderr) != 0 || json.Unmarshal(out.Bytes(), &v) != nil {
			t.Fatal(args, out.String(), stderr.String())
		}
		return v.Data
	}
	for _, query := range []string{"atlas", "résumé", "RÉSUMÉ", "--project"} {
		items := maps(read("search", "--source", "codex", "--limit", "1", "--", query)["items"])
		if len(items) != 1 || items[0]["conversationId"] != id || integer(items[0]["seq"]) != 1 {
			t.Fatal(query, items)
		}
	}
	page := read("session", "messages", id, "--last", "1")
	if items := maps(page["messages"]); len(items) != 1 || integer(items[0]["seq"]) != 1 || page["hasMore"] != true || integer(page["nextOffset"]) != 1 {
		t.Fatal(page)
	}
	page = read("session", "messages", id, "--last", "1", "--offset", "1")
	if items := maps(page["messages"]); len(items) != 1 || integer(items[0]["seq"]) != 0 || page["hasMore"] != false || page["nextOffset"] != nil {
		t.Fatal(page)
	}
	if page = read("session", "list", "--limit", "1"); page["hasMore"] != true || integer(page["nextOffset"]) != 1 {
		t.Fatal(page)
	}
	if page = read("session", "list", "--source", "codex"); len(maps(page["items"])) != 1 || page["hasMore"] != false {
		t.Fatal(page)
	}
}

func TestAgentCLIMove(t *testing.T) {
	home := t.TempDir()
	setFixtureHome(t, home)
	t.Setenv("MEMODOCK_DATA_DIR", "")
	project := t.TempDir()
	t.Chdir(project)
	location, err := OpenLocation()
	if err != nil {
		t.Fatal(err)
	}
	defer location.Close()
	old := location.Directory
	s, err := OpenStore(old)
	if err != nil {
		t.Fatal(err)
	}
	id := projectDialog(t, s, project, "old", M{"role": "user", "content": "Atlas uses SQLite"})
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	if err = (CLIInstallation{Executable: filepath.Join(home, "MemoDock")}).Save(old); err != nil {
		t.Fatal(err)
	}
	dst, err := location.Destination(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = location.Move(dst); err != nil {
		t.Fatal(err)
	}
	s, err = OpenStore(dst)
	if err != nil {
		t.Fatal(err)
	}
	projectDialog(t, s, project, "new", M{"role": "assistant", "content": "Second updated location"})
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	run := func(code int, input string, args ...string) M {
		t.Helper()
		var out, stderr bytes.Buffer
		var v struct{ Data M }
		if got := AgentCLI(args, strings.NewReader(input), &out, &stderr); got != code || (got == 0 && json.Unmarshal(out.Bytes(), &v) != nil) {
			t.Fatal(args, got, out.String(), stderr.String())
		}
		return v.Data
	}
	paths := []string{"", old, dst}
	alias := filepath.Join(home, "alias")
	if e := os.Symlink(old, alias); e == nil {
		paths = append(paths, alias)
	}
	for _, path := range paths {
		t.Setenv("MEMODOCK_DATA_DIR", path)
		if hits := maps(run(0, "", "search", "Second")["items"]); len(hits) != 1 {
			t.Fatal(path, hits)
		}
	}
	t.Setenv("MEMODOCK_DATA_DIR", "")
	proposal := M{"conversationId": id, "seq": 0, "kind": "rule", "summary": "Atlas uses SQLite"}
	run(0, jsonText(proposal), "memory", "propose", "--stdin")
	for dir, want := range map[string]int{dst: 1, old: 0} {
		db, err := OpenSnapshot(dir)
		if err != nil {
			t.Fatal(err)
		}
		ctx := projectView(t, NewMemory(db), project, "")
		if err = db.Close(); err != nil || ctx.Proposals != want {
			t.Fatal(dir, ctx.Proposals, err)
		}
	}
	var out, stderr bytes.Buffer
	event := &delayedWorkBody{Reader: strings.NewReader(jsonText(proposal)), before: func() {
		if lock, err := lockLocation(home, true); err == nil {
			lock.Close()
			t.Fatal("读取提案时不应允许迁移")
		}
		if err := (CLIInstallation{}).Save(dst); err != nil {
			t.Fatal(err)
		}
	}}
	if AgentCLI([]string{"memory", "propose", "--stdin"}, event, &out, &stderr) != 1 || out.Len() != 0 || !strings.Contains(stderr.String(), "Enable CLI") {
		t.Fatal("等待输入时撤销授权不应继续写入", out.String(), stderr.String())
	}
	for _, path := range paths {
		t.Setenv("MEMODOCK_DATA_DIR", path)
		run(1, "", "status")
		run(1, jsonText(proposal), "memory", "propose", "--stdin")
	}
}
