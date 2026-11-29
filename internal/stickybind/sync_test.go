package stickybind

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

type mockHost struct {
	entries []HostAuthEntry
	files   map[string]json.RawMessage // auth_index -> json
	names   map[string]string
	paths   map[string]string // auth_index -> backing path returned by GetAuth
	reads   map[string]int    // auth_index -> GetAuth call count
	saved   map[string]json.RawMessage
	logs    []string
}

// fileEntry builds a list entry carrying the verifiable file-source metadata
// the safety gates expect: source=file, non-empty backing path and a
// single-segment .json name. GetAuth answers with the same path unless the
// test overrides m.paths.
func fileEntry(authIndex, id, name, provider string) HostAuthEntry {
	return HostAuthEntry{
		ID:        id,
		AuthIndex: authIndex,
		Name:      name,
		Provider:  provider,
		Source:    "file",
		Path:      filepath.Join("auths", name),
	}
}

func (m *mockHost) ListAuths() ([]HostAuthEntry, error) { return m.entries, nil }
func (m *mockHost) GetAuth(authIndex string) (AuthGetResult, error) {
	if m.reads == nil {
		m.reads = map[string]int{}
	}
	m.reads[authIndex]++
	raw, ok := m.files[authIndex]
	if !ok {
		return AuthGetResult{}, fmt.Errorf("missing %s", authIndex)
	}
	path := m.paths[authIndex]
	if path == "" {
		// default to the listed backing path so fixtures stay consistent
		for _, e := range m.entries {
			if e.AuthIndex == authIndex {
				path = e.Path
				break
			}
		}
	}
	return AuthGetResult{
		AuthIndex: authIndex,
		Name:      m.names[authIndex],
		Path:      path,
		JSON:      raw,
	}, nil
}
func (m *mockHost) SaveAuth(name string, rawJSON json.RawMessage) error {
	if m.saved == nil {
		m.saved = map[string]json.RawMessage{}
	}
	m.saved[name] = append(json.RawMessage(nil), rawJSON...)
	// update underlying by name match
	for idx, n := range m.names {
		if n == name {
			m.files[idx] = append(json.RawMessage(nil), rawJSON...)
		}
	}
	return nil
}
func (m *mockHost) Log(level, message string) {
	m.logs = append(m.logs, level+":"+message)
}

func TestSyncOnceWritesEmptyProxy(t *testing.T) {
	entry := fileEntry("idx1", "xai-a.json", "xai-a.json", "xai")
	entry.Email = "a@example.com"
	host := &mockHost{
		entries: []HostAuthEntry{entry},
		files: map[string]json.RawMessage{
			"idx1": json.RawMessage(`{"type":"xai","email":"a@example.com","access_token":"t"}`),
		},
		names: map[string]string{"idx1": "xai-a.json"},
	}
	b := &Binder{
		Cfg:    Defaults(),
		Host:   host,
		Getenv: func(string) string { return "tok" },
	}
	wrote, skipped, unchanged, failed, err := b.SyncOnce()
	if err != nil {
		t.Fatal(err)
	}
	if wrote != 1 || skipped != 0 || unchanged != 0 || failed != 0 {
		t.Fatalf("stats wrote=%d skipped=%d unchanged=%d failed=%d", wrote, skipped, unchanged, failed)
	}
	raw := host.saved["xai-a.json"]
	var meta map[string]any
	if err := json.Unmarshal(raw, &meta); err != nil {
		t.Fatal(err)
	}
	proxy, _ := meta["proxy_url"].(string)
	wantPrefix := "socks5h://default."
	if proxy == "" || len(proxy) < len(wantPrefix) || proxy[:len(wantPrefix)] != wantPrefix {
		t.Fatalf("proxy = %q, want prefix %q", proxy, wantPrefix)
	}
	if RedactProxyURL(proxy) == proxy {
		t.Fatalf("should redact: %q", proxy)
	}
}

func TestSyncOnceSkipsExistingProxy(t *testing.T) {
	host := &mockHost{
		entries: []HostAuthEntry{fileEntry("idx2", "xai-b.json", "xai-b.json", "xai")},
		files: map[string]json.RawMessage{
			"idx2": json.RawMessage(`{"type":"xai","proxy_url":"socks5h://default.custom:tok@resin:2260"}`),
		},
		names: map[string]string{"idx2": "xai-b.json"},
	}
	cfg := Defaults()
	cfg.RebindOnChange = false // v0.1 behaviour: never touch existing bindings
	b := &Binder{Cfg: cfg, Host: host, Getenv: func(string) string { return "tok" }}
	wrote, skipped, _, failed, err := b.SyncOnce()
	if err != nil {
		t.Fatal(err)
	}
	if wrote != 0 || skipped != 1 || failed != 0 {
		t.Fatalf("wrote=%d skipped=%d failed=%d", wrote, skipped, failed)
	}
	if len(host.saved) != 0 {
		t.Fatalf("unexpected save: %#v", host.saved)
	}
}

func TestSyncOnceIdempotentSecondPass(t *testing.T) {
	entry := fileEntry("idx3", "id1", "xai-c.json", "xai")
	entry.Email = "c@example.com"
	host := &mockHost{
		entries: []HostAuthEntry{entry},
		files: map[string]json.RawMessage{
			"idx3": json.RawMessage(`{"type":"xai","email":"c@example.com"}`),
		},
		names: map[string]string{"idx3": "xai-c.json"},
	}
	cfg := Defaults()
	cfg.OnlyIfEmpty = false
	cfg.OverwriteExisting = true
	b := &Binder{Cfg: cfg, Host: host, Getenv: func(string) string { return "tok" }}
	if _, _, _, _, err := b.SyncOnce(); err != nil {
		t.Fatal(err)
	}
	wrote, skipped, unchanged, failed, err := b.SyncOnce()
	if err != nil {
		t.Fatal(err)
	}
	if wrote != 0 || failed != 0 {
		t.Fatalf("second pass wrote=%d failed=%d skipped=%d unchanged=%d", wrote, failed, skipped, unchanged)
	}
	if unchanged != 1 && skipped != 1 {
		// with overwrite true and same URL -> unchanged
		t.Fatalf("expected unchanged/skip, got wrote=%d skipped=%d unchanged=%d", wrote, skipped, unchanged)
	}
}

// noopSaveHost pretends writes succeed while the stored file never changes,
// simulating an external writer that keeps reverting the value.
type noopSaveHost struct{ mockHost }

func (m *noopSaveHost) SaveAuth(name string, rawJSON json.RawMessage) error { return nil }

func TestSyncOnceWriteBackoffWhenExternalWriterReverts(t *testing.T) {
	host := &noopSaveHost{mockHost{
		entries: []HostAuthEntry{fileEntry("idx9", "id1", "codex-c.json", "codex")},
		files: map[string]json.RawMessage{
			// stored value never changes even though SaveAuth "succeeds"
			"idx9": json.RawMessage(`{"type":"codex","proxy_url":"socks5h://oldpool.old:tok@resin:2260"}`),
		},
		names: map[string]string{"idx9": "codex-c.json"},
	}}
	cfg := Defaults()
	cfg.RebindOnChange = true
	cfg.ProxyByType = map[string]string{"codex": "socks5h://pool-a.{account}:tok1@resin:2260"}
	b := &Binder{Cfg: cfg, Host: host, Getenv: func(string) string { return "tok" }}
	wrote, _, _, failed, err := b.SyncOnce()
	if err != nil || wrote != 1 || failed != 0 {
		t.Fatalf("first pass wrote=%d failed=%d err=%v", wrote, failed, err)
	}
	wrote, skipped, _, failed, err := b.SyncOnce()
	if err != nil {
		t.Fatal(err)
	}
	if wrote != 0 || failed != 0 {
		t.Fatalf("second pass must back off: wrote=%d failed=%d skipped=%d", wrote, failed, skipped)
	}
	found := false
	for _, l := range host.logs {
		if strings.Contains(l, "reason=write_backoff") {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected write_backoff skip, logs=%v", host.logs)
	}
}

func TestSameProxyCompareToleratesRawNonASCII(t *testing.T) {
	// an old binding stored with raw non-ASCII and the properly escaped
	// target describe the same logical URL and must not trigger a rewrite
	raw := "socks5h://gpt-proxy.nv重授权-x.json:tok@resin:2260"
	escaped := RenderProxyEntry("socks5h://gpt-proxy.{account}:tok@resin:2260", "nv重授权-x.json")
	if !sameProxyURL(raw, escaped) {
		t.Fatalf("raw form must compare equal to escaped form:\nraw=%q\nesc=%q", raw, escaped)
	}
}

func TestSyncOnceSkipsRuntimeOnlyAndDisabled(t *testing.T) {
	rt := fileEntry("r1", "rt.json", "rt.json", "xai")
	rt.RuntimeOnly = true
	dis := fileEntry("d1", "dis.json", "dis.json", "xai")
	dis.Disabled = true
	host := &mockHost{
		entries: []HostAuthEntry{rt, dis},
		files:   map[string]json.RawMessage{},
		names:   map[string]string{},
	}
	b := &Binder{Cfg: Defaults(), Host: host, Getenv: func(string) string { return "tok" }}
	wrote, skipped, _, failed, err := b.SyncOnce()
	if err != nil {
		t.Fatal(err)
	}
	if wrote != 0 || skipped != 2 || failed != 0 {
		t.Fatalf("wrote=%d skipped=%d failed=%d", wrote, skipped, failed)
	}
}

// TestSyncOnceRejectsUnknownProviderBeforeRead pins the pre-read identity
// gate: empty or unknown providers are skipped without ever reading the
// auth JSON or saving, no matter which proxy configuration would apply.
func TestSyncOnceRejectsUnknownProviderBeforeRead(t *testing.T) {
	cases := []struct {
		name     string
		provider string
		include  []string
		otherURL string
	}{
		{"empty provider default config", "", nil, ""},
		{"unknown provider default config", "unknown", nil, ""},
		{"mixed case unknown no include", "UnKnOwN", nil, ""},
		{"empty provider include unknown", "", []string{"unknown"}, ""},
		{"unknown provider include match", "UNKNOWN", []string{"unknown"}, ""},
		{"unknown provider other fallback", "unknown", nil, "socks5h://pool-b.{account}:tok2@resin:2260"},
		{"empty provider other fallback", "", nil, "socks5h://pool-b.{account}:tok2@resin:2260"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			entry := fileEntry("idx-unk", "generic.json", "generic.json", tc.provider)
			host := &mockHost{
				entries: []HostAuthEntry{entry},
				files: map[string]json.RawMessage{
					"idx-unk": json.RawMessage(`{"type":"unknown","email":"g@example.com"}`),
				},
				names: map[string]string{"idx-unk": "generic.json"},
			}
			cfg := Defaults()
			cfg.IncludeProviders = tc.include
			cfg.OtherProxyURL = tc.otherURL
			b := &Binder{Cfg: cfg, Host: host, Getenv: func(string) string { return "tok" }}
			wrote, skipped, _, failed, err := b.SyncOnce()
			if err != nil {
				t.Fatal(err)
			}
			if wrote != 0 || skipped != 1 || failed != 0 {
				t.Fatalf("wrote=%d skipped=%d failed=%d", wrote, skipped, failed)
			}
			if host.reads["idx-unk"] != 0 {
				t.Fatalf("GetAuth must not be called, reads=%d", host.reads["idx-unk"])
			}
			if len(host.saved) != 0 {
				t.Fatalf("SaveAuth must not be called: %#v", host.saved)
			}
			found := false
			for _, l := range host.logs {
				if strings.Contains(l, "reason=unknown_provider") {
					found = true
				}
			}
			if !found {
				t.Fatalf("expected unknown_provider skip, logs=%v", host.logs)
			}
		})
	}
}

func logContains(logs []string, substr string) bool {
	for _, l := range logs {
		if strings.Contains(l, substr) {
			return true
		}
	}
	return false
}

// TestSyncOnceRejectsUnsafeSourcesBeforeRead pins the pre-read source gates:
// entries without verifiable file metadata, with unsafe save names or with
// nested path-like identities never reach GetAuth or SaveAuth, and every
// rejection reports one stable reason.
func TestSyncOnceRejectsUnsafeSourcesBeforeRead(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*HostAuthEntry)
		want   string
	}{
		{"missing source", func(e *HostAuthEntry) { e.Source = "" }, "invalid_auth_source"},
		{"non-file source", func(e *HostAuthEntry) { e.Source = "runtime" }, "invalid_auth_source"},
		{"missing backing path", func(e *HostAuthEntry) { e.Path = "" }, "invalid_auth_source"},
		{"non-json save name", func(e *HostAuthEntry) { e.Name = "state.txt" }, "unsafe_save_name"},
		{"traversal save name", func(e *HostAuthEntry) { e.Name = "../evil.json" }, "unsafe_save_name"},
		{"absolute save name", func(e *HostAuthEntry) { e.Name = "/etc/passwd.json" }, "unsafe_save_name"},
		{"nested id with basename name", func(e *HostAuthEntry) {
			e.ID = ".plugin-state/state.json"
			e.Name = "state.json"
		}, "nested_auth_source"},
		{"nested id with valid provider", func(e *HostAuthEntry) {
			e.ID = "nested/credential.json"
			e.Path = filepath.Join("auths", "nested", "credential.json")
			e.Provider = "codex"
		}, "nested_auth_source"},
		{"traversal id", func(e *HostAuthEntry) { e.ID = "../outside.json" }, "nested_auth_source"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			entry := fileEntry("idx-src", "codex-a.json", "codex-a.json", "codex")
			tc.mutate(&entry)
			host := &mockHost{
				entries: []HostAuthEntry{entry},
				files:   map[string]json.RawMessage{"idx-src": json.RawMessage(`{"type":"codex"}`)},
				names:   map[string]string{"idx-src": "codex-a.json"},
			}
			cfg := Defaults()
			cfg.ProxyByType = map[string]string{"codex": "socks5h://pool-a.{account}:tok1@resin:2260"}
			b := &Binder{Cfg: cfg, Host: host, Getenv: func(string) string { return "tok" }}
			wrote, skipped, _, failed, err := b.SyncOnce()
			if err != nil {
				t.Fatal(err)
			}
			if wrote != 0 || skipped != 1 || failed != 0 {
				t.Fatalf("wrote=%d skipped=%d failed=%d", wrote, skipped, failed)
			}
			if host.reads["idx-src"] != 0 {
				t.Fatalf("GetAuth must not be called, reads=%d", host.reads["idx-src"])
			}
			if len(host.saved) != 0 {
				t.Fatalf("SaveAuth must not be called: %#v", host.saved)
			}
			if !logContains(host.logs, "reason="+tc.want) {
				t.Fatalf("expected reason=%s, logs=%v", tc.want, host.logs)
			}
		})
	}
}

// TestSyncOnceOpaqueCustomIDPassesSourceGate proves the path-like ID checks
// do not misfire on opaque identifiers used by custom providers.
func TestSyncOnceOpaqueCustomIDPassesSourceGate(t *testing.T) {
	entry := fileEntry("idx-relay", "relay-42", "relay-a.json", "my-relay")
	host := &mockHost{
		entries: []HostAuthEntry{entry},
		files:   map[string]json.RawMessage{"idx-relay": json.RawMessage(`{"type":"my-relay"}`)},
		names:   map[string]string{"idx-relay": "relay-a.json"},
	}
	cfg := Defaults()
	// verbatim entry (no {account}): written exactly as configured
	cfg.ProxyByType = map[string]string{"my-relay": "http://alice:s3cret@proxy.example:8080"}
	b := &Binder{Cfg: cfg, Host: host, Getenv: func(string) string { return "tok" }}
	wrote, _, _, failed, err := b.SyncOnce()
	if err != nil {
		t.Fatal(err)
	}
	if wrote != 1 || failed != 0 {
		t.Fatalf("wrote=%d failed=%d", wrote, failed)
	}
	if host.reads["idx-relay"] != 1 {
		t.Fatalf("opaque custom id must be read once, reads=%d", host.reads["idx-relay"])
	}
	var meta map[string]any
	if err := json.Unmarshal(host.saved["relay-a.json"], &meta); err != nil {
		t.Fatal(err)
	}
	if proxy, _ := meta["proxy_url"].(string); proxy != "http://alice:s3cret@proxy.example:8080" {
		t.Fatalf("proxy = %q", proxy)
	}
}

// mismatchedIndexHost simulates a host whose auth.get reply names a
// different auth index than the one that was requested.
type mismatchedIndexHost struct{ *mockHost }

func (m *mismatchedIndexHost) GetAuth(authIndex string) (AuthGetResult, error) {
	res, err := m.mockHost.GetAuth(authIndex)
	if err == nil {
		res.AuthIndex = "other-index"
	}
	return res, err
}

// emptyPathHost simulates a host whose auth.get reply carries no backing
// path even though the listing did.
type emptyPathHost struct{ *mockHost }

func (m *emptyPathHost) GetAuth(authIndex string) (AuthGetResult, error) {
	res, err := m.mockHost.GetAuth(authIndex)
	res.Path = ""
	return res, err
}

func newCodexEntryHost() *mockHost {
	return &mockHost{
		entries: []HostAuthEntry{fileEntry("idx-mm", "id1", "codex-a.json", "codex")},
		files:   map[string]json.RawMessage{"idx-mm": json.RawMessage(`{"type":"codex"}`)},
		names:   map[string]string{"idx-mm": "codex-a.json"},
	}
}

// TestSyncOnceRejectsInconsistentReadResult pins the post-read consistency
// gate: when the read result drifts from the listed entry (different index,
// backing path or name) or carries an unsafe save name, the binder skips
// with a stable reason and never saves; the source JSON stays untouched.
func TestSyncOnceRejectsInconsistentReadResult(t *testing.T) {
	cases := []struct {
		name    string
		newHost func() (*mockHost, HostAPI)
		want    string
	}{
		{"auth index changed", func() (*mockHost, HostAPI) {
			m := newCodexEntryHost()
			return m, &mismatchedIndexHost{mockHost: m}
		}, "source_mismatch"},
		{"backing path changed", func() (*mockHost, HostAPI) {
			m := newCodexEntryHost()
			m.paths = map[string]string{"idx-mm": filepath.Join("auths", "renamed.json")}
			return m, m
		}, "source_mismatch"},
		{"backing path missing", func() (*mockHost, HostAPI) {
			m := newCodexEntryHost()
			return m, &emptyPathHost{mockHost: m}
		}, "source_mismatch"},
		{"name changed", func() (*mockHost, HostAPI) {
			m := newCodexEntryHost()
			m.names = map[string]string{"idx-mm": "codex-renamed.json"}
			return m, m
		}, "source_mismatch"},
		{"name missing", func() (*mockHost, HostAPI) {
			m := newCodexEntryHost()
			m.names = map[string]string{"idx-mm": ""}
			return m, m
		}, "source_mismatch"},
		{"unsafe returned name", func() (*mockHost, HostAPI) {
			m := newCodexEntryHost()
			m.names = map[string]string{"idx-mm": "../evil.json"}
			return m, m
		}, "unsafe_save_name"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mock, host := tc.newHost()
			source := mock.files["idx-mm"]
			cfg := Defaults()
			cfg.ProxyByType = map[string]string{"codex": "socks5h://pool-a.{account}:tok1@resin:2260"}
			b := &Binder{Cfg: cfg, Host: host, Getenv: func(string) string { return "tok" }}
			wrote, skipped, _, failed, err := b.SyncOnce()
			if err != nil {
				t.Fatal(err)
			}
			if wrote != 0 || skipped != 1 || failed != 0 {
				t.Fatalf("wrote=%d skipped=%d failed=%d", wrote, skipped, failed)
			}
			if len(mock.saved) != 0 {
				t.Fatalf("SaveAuth must not be called: %#v", mock.saved)
			}
			if string(mock.files["idx-mm"]) != string(source) {
				t.Fatalf("source JSON must stay unchanged: %s", mock.files["idx-mm"])
			}
			if !logContains(mock.logs, "reason="+tc.want) {
				t.Fatalf("expected reason=%s, logs=%v", tc.want, mock.logs)
			}
		})
	}
}

func countReason(logs []string, substr string) int {
	n := 0
	for _, l := range logs {
		if strings.Contains(l, substr) {
			n++
		}
	}
	return n
}

// TestSyncOnceSafeRejectsAreStableAcrossPasses pins the no-side-effect rule:
// a rejected entry stays rejected on every pass with the same stable reason,
// never saves, leaves the source JSON alone, and never touches the binder's
// write history or backoff state.
func TestSyncOnceSafeRejectsAreStableAcrossPasses(t *testing.T) {
	entry := fileEntry("idx-safe", ".app/state.json", "state.json", "codex")
	host := &mockHost{
		entries: []HostAuthEntry{entry},
		files:   map[string]json.RawMessage{"idx-safe": json.RawMessage(`{"type":"codex"}`)},
		names:   map[string]string{"idx-safe": "state.json"},
	}
	cfg := Defaults()
	cfg.ProxyByType = map[string]string{"codex": "socks5h://pool-a.{account}:tok1@resin:2260"}
	b := &Binder{Cfg: cfg, Host: host, Getenv: func(string) string { return "tok" }}
	for pass := 1; pass <= 2; pass++ {
		wrote, skipped, _, failed, err := b.SyncOnce()
		if err != nil {
			t.Fatal(err)
		}
		if wrote != 0 || skipped != 1 || failed != 0 {
			t.Fatalf("pass %d: wrote=%d skipped=%d failed=%d", pass, wrote, skipped, failed)
		}
		if len(host.saved) != 0 {
			t.Fatalf("pass %d: SaveAuth must not be called: %#v", pass, host.saved)
		}
		if len(host.files) != 1 || string(host.files["idx-safe"]) != `{"type":"codex"}` {
			t.Fatalf("pass %d: source JSON must stay unchanged", pass)
		}
		if b.lastWritten != nil || b.backoffSkips != nil {
			t.Fatalf("pass %d: binding state must stay untouched: lastWritten=%#v backoffSkips=%#v", pass, b.lastWritten, b.backoffSkips)
		}
		if got := countReason(host.logs, "reason=nested_auth_source"); got != pass {
			t.Fatalf("pass %d: expected %d nested_auth_source skips, got %d (logs=%v)", pass, pass, got, host.logs)
		}
	}
}

// TestSyncOnceSafeCustomProviderUsesOtherFallback keeps the fallback proxy
// path alive for non-empty custom providers with a verifiable root-level
// file source: the safety gates must not degrade into a built-in whitelist.
func TestSyncOnceSafeCustomProviderUsesOtherFallback(t *testing.T) {
	entry := fileEntry("idx-custom", "custom-cred.json", "custom-cred.json", "my-relay")
	entry.Email = "u@example.com"
	host := &mockHost{
		entries: []HostAuthEntry{entry},
		files: map[string]json.RawMessage{
			"idx-custom": json.RawMessage(`{"type":"my-relay","email":"u@example.com"}`),
		},
		names: map[string]string{"idx-custom": "custom-cred.json"},
	}
	cfg := Defaults()
	cfg.OtherProxyURL = "socks5h://pool-b.{account}:tok2@resin:2260"
	b := &Binder{Cfg: cfg, Host: host, Getenv: func(string) string { return "tok" }}
	wrote, skipped, _, failed, err := b.SyncOnce()
	if err != nil {
		t.Fatal(err)
	}
	if wrote != 1 || skipped != 0 || failed != 0 {
		t.Fatalf("wrote=%d skipped=%d failed=%d", wrote, skipped, failed)
	}
	var meta map[string]any
	if err := json.Unmarshal(host.saved["custom-cred.json"], &meta); err != nil {
		t.Fatal(err)
	}
	proxy, _ := meta["proxy_url"].(string)
	// {account} expanded with the account derived from auth_id (custom-cred.json)
	if proxy != "socks5h://pool-b.custom-cred.json:tok2@resin:2260" {
		t.Fatalf("proxy = %q", proxy)
	}
}

func TestSyncOnceRebindsOnChange(t *testing.T) {
	entry := fileEntry("idx4", "id1", "codex-a.json", "codex")
	entry.Email = "a@example.com"
	host := &mockHost{
		entries: []HostAuthEntry{entry},
		files: map[string]json.RawMessage{
			"idx4": json.RawMessage(`{"type":"codex","email":"a@example.com","proxy_url":"socks5h://old-pool.oldacc:tok@resin:2260"}`),
		},
		names: map[string]string{"idx4": "codex-a.json"},
	}
	cfg := Defaults()
	cfg.RebindOnChange = true // opt-in: rewrite existing bindings when target changes
	cfg.ProxyByType = map[string]string{"codex": "socks5h://pool-a.{account}:tok1@resin:2260"}
	b := &Binder{Cfg: cfg, Host: host, Getenv: func(string) string { return "tok" }}
	wrote, skipped, unchanged, failed, err := b.SyncOnce()
	if err != nil {
		t.Fatal(err)
	}
	if wrote != 1 || skipped != 0 || unchanged != 0 || failed != 0 {
		t.Fatalf("rebind stats wrote=%d skipped=%d unchanged=%d failed=%d", wrote, skipped, unchanged, failed)
	}
	var meta map[string]any
	if err := json.Unmarshal(host.saved["codex-a.json"], &meta); err != nil {
		t.Fatal(err)
	}
	proxy, _ := meta["proxy_url"].(string)
	// {account} expanded with the account derived from auth_id (id1)
	if proxy != "socks5h://pool-a.id1:tok1@resin:2260" {
		t.Fatalf("proxy = %q", proxy)
	}
}

func TestSyncOnceRebindSkipsWhenDisabled(t *testing.T) {
	host := &mockHost{
		entries: []HostAuthEntry{fileEntry("idx5", "id1", "codex-b.json", "codex")},
		files: map[string]json.RawMessage{
			"idx5": json.RawMessage(`{"type":"codex","proxy_url":"socks5h://old-pool.oldacc:tok@resin:2260"}`),
		},
		names: map[string]string{"idx5": "codex-b.json"},
	}
	cfg := Defaults()
	cfg.RebindOnChange = false
	cfg.ProxyByType = map[string]string{"codex": "socks5h://pool-a.{account}:tok1@resin:2260"}
	b := &Binder{Cfg: cfg, Host: host, Getenv: func(string) string { return "tok" }}
	wrote, skipped, _, failed, err := b.SyncOnce()
	if err != nil {
		t.Fatal(err)
	}
	if wrote != 0 || skipped != 1 || failed != 0 {
		t.Fatalf("wrote=%d skipped=%d failed=%d", wrote, skipped, failed)
	}
}

func TestSyncOnceOtherFallbackForUnknownType(t *testing.T) {
	entry := fileEntry("idx6", "id9", "gemini-a.json", "gemini")
	entry.Email = "g@example.com"
	host := &mockHost{
		entries: []HostAuthEntry{entry},
		files: map[string]json.RawMessage{
			"idx6": json.RawMessage(`{"type":"gemini","email":"g@example.com"}`),
		},
		names: map[string]string{"idx6": "gemini-a.json"},
	}
	cfg := Defaults()
	cfg.OtherProxyURL = "socks5h://pool-b.{account}:tok2@resin:2260"
	b := &Binder{Cfg: cfg, Host: host, Getenv: func(string) string { return "tok" }}
	wrote, _, _, failed, err := b.SyncOnce()
	if err != nil {
		t.Fatal(err)
	}
	if wrote != 1 || failed != 0 {
		t.Fatalf("wrote=%d failed=%d", wrote, failed)
	}
	var meta map[string]any
	if err := json.Unmarshal(host.saved["gemini-a.json"], &meta); err != nil {
		t.Fatal(err)
	}
	proxy, _ := meta["proxy_url"].(string)
	if proxy != "socks5h://pool-b.id9:tok2@resin:2260" {
		t.Fatalf("proxy = %q", proxy)
	}
}

func TestSyncOnceVerbatimEntrySharedByType(t *testing.T) {
	entry := fileEntry("idx7", "id2", "claude-a.json", "claude")
	entry.Email = "c@example.com"
	host := &mockHost{
		entries: []HostAuthEntry{entry},
		files: map[string]json.RawMessage{
			"idx7": json.RawMessage(`{"type":"claude","email":"c@example.com"}`),
		},
		names: map[string]string{"idx7": "claude-a.json"},
	}
	cfg := Defaults()
	// no {account} placeholder: the entry is used verbatim, shared by the type
	cfg.ProxyByType = map[string]string{"claude": "http://alice:s3cret@proxy.example:8080"}
	b := &Binder{Cfg: cfg, Host: host, Getenv: func(string) string { return "tok" }}
	wrote, _, _, failed, err := b.SyncOnce()
	if err != nil {
		t.Fatal(err)
	}
	if wrote != 1 || failed != 0 {
		t.Fatalf("wrote=%d failed=%d", wrote, failed)
	}
	var meta map[string]any
	if err := json.Unmarshal(host.saved["claude-a.json"], &meta); err != nil {
		t.Fatal(err)
	}
	proxy, _ := meta["proxy_url"].(string)
	if proxy != "http://alice:s3cret@proxy.example:8080" {
		t.Fatalf("plain proxy should be written verbatim: %q", proxy)
	}
}

func TestSyncOnceDottedIdentitySharedAcrossType(t *testing.T) {
	host := &mockHost{
		entries: []HostAuthEntry{
			fileEntry("i1", "id1", "kimi-a.json", "kimi"),
			fileEntry("i2", "id2", "kimi-b.json", "kimi"),
		},
		files: map[string]json.RawMessage{
			"i1": json.RawMessage(`{"type":"kimi"}`),
			"i2": json.RawMessage(`{"type":"kimi"}`),
		},
		names: map[string]string{"i1": "kimi-a.json", "i2": "kimi-b.json"},
	}
	cfg := Defaults()
	cfg.ProxyByType = map[string]string{"kimi": "socks5h://pool-x.fixedacc:tok@resin:2260"}
	b := &Binder{Cfg: cfg, Host: host, Getenv: func(string) string { return "tok" }}
	wrote, _, _, failed, err := b.SyncOnce()
	if err != nil {
		t.Fatal(err)
	}
	if wrote != 2 || failed != 0 {
		t.Fatalf("wrote=%d failed=%d", wrote, failed)
	}
	want := "socks5h://pool-x.fixedacc:tok@resin:2260"
	for name, raw := range host.saved {
		var meta map[string]any
		if err := json.Unmarshal(raw, &meta); err != nil {
			t.Fatal(err)
		}
		if proxy, _ := meta["proxy_url"].(string); proxy != want {
			t.Fatalf("%s proxy = %q, want fixed identity %q", name, proxy, want)
		}
	}
}

func TestSyncOnceLegacyPathStillWorksWithoutTypedConfig(t *testing.T) {
	host := &mockHost{
		entries: []HostAuthEntry{fileEntry("idx8", "id1", "xai-d.json", "xai")},
		files:   map[string]json.RawMessage{"idx8": json.RawMessage(`{"type":"xai"}`)},
		names:   map[string]string{"idx8": "xai-d.json"},
	}
	cfg := Defaults()
	b := &Binder{Cfg: cfg, Host: host, Getenv: func(string) string { return "tok" }}
	wrote, _, _, failed, err := b.SyncOnce()
	if err != nil {
		t.Fatal(err)
	}
	if wrote != 1 || failed != 0 {
		t.Fatalf("wrote=%d failed=%d", wrote, failed)
	}
	var meta map[string]any
	if err := json.Unmarshal(host.saved["xai-d.json"], &meta); err != nil {
		t.Fatal(err)
	}
	proxy, _ := meta["proxy_url"].(string)
	if !contains(proxy, "default.id1") {
		t.Fatalf("legacy platform expansion broken: %q", proxy)
	}
}
