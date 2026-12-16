package access

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestViewerTokensAndSessions(t *testing.T) {
	dir := t.TempDir()
	s := Open(dir)
	if state, _ := s.ViewerState(); state != StateOpen {
		t.Fatal("new installation must be open")
	}
	a, av, err := s.AddViewer(" RAI ")
	if err != nil {
		t.Fatal(err)
	}
	if len(a) != 12 || strings.Trim(a, alphabet) != "" || av.Name != "RAI" {
		t.Fatalf("unexpected generated token or name: %q, %q", a, av.Name)
	}
	if life := av.ExpiresAt.Sub(av.CreatedAt); life != 21*24*time.Hour {
		t.Fatalf("token lifetime %s, want 21 days", life)
	}
	b, bv, err := s.AddViewer("OBS")
	if err != nil {
		t.Fatal(err)
	}
	if a == b {
		t.Fatal("duplicate tokens")
	}
	if _, _, err := s.AddViewer("rai"); err == nil {
		t.Fatal("duplicate name accepted")
	}
	for _, invalid := range []string{"", "?", strings.Repeat("x", 41)} {
		if _, _, err := s.AddViewer(invalid); err == nil {
			t.Fatalf("invalid name %q accepted", invalid)
		}
	}
	cookie, expiry, err := s.IssueSession(av.ID)
	if err != nil || !expiry.Equal(av.ExpiresAt) {
		t.Fatalf("issue session: %v", err)
	}
	if got, decision := s.VerifySession(cookie); decision != Allowed || got.ID != av.ID {
		t.Fatal("valid session refused")
	}
	if _, decision := s.VerifySession(cookie + "x"); decision != Invalid {
		t.Fatal("tampered session accepted")
	}
	if _, decision := s.VerifyViewer(strings.Repeat("a", 129)); decision != Invalid {
		t.Fatal("oversized token accepted")
	}
	reopened := Open(dir)
	if got, decision := reopened.VerifyViewer(a); decision != Allowed || got.ID != av.ID {
		t.Fatal("token did not survive reopen")
	}
	if _, decision := reopened.VerifySession(cookie); decision != Allowed {
		t.Fatal("session did not survive reopen")
	}
	raw, err := os.ReadFile(filepath.Join(dir, filename))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), a) || strings.Contains(string(raw), b) {
		t.Fatal("file contains a token value")
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(dir, filename))
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("file permissions: %v %v", info, err)
		}
	}
	if err := s.RevokeViewer(av.ID); err != nil {
		t.Fatal(err)
	}
	if _, decision := s.VerifyViewer(a); decision != Invalid {
		t.Fatal("revoked token accepted")
	}
	if _, decision := s.VerifySession(cookie); decision != Invalid {
		t.Fatal("revoked session accepted")
	}
	if _, decision := s.VerifyViewer(b); decision != Allowed {
		t.Fatal("other token affected by revocation")
	}
	replacement, replacementViewer, err := s.RegenerateViewer(bv.ID)
	if err != nil || replacement == b || replacementViewer.ID == bv.ID || replacementViewer.Name != bv.Name {
		t.Fatalf("regeneration: %v", err)
	}
	if err := s.RevokeViewer(replacementViewer.ID); err != nil {
		t.Fatal(err)
	}
	if state, _ := s.ViewerState(); state != StateOpen {
		t.Fatal("revoking the last token must restore open access")
	}
	if _, decision := s.VerifyViewer(""); decision != Allowed {
		t.Fatal("open mode requires credentials")
	}
}

func TestExpiryAndRecovery(t *testing.T) {
	dir := t.TempDir()
	s := Open(dir)
	now := time.Date(2026, 11, 6, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	token, viewer, err := s.AddViewer("expired")
	if err != nil {
		t.Fatal(err)
	}
	cookie, _, err := s.IssueSession(viewer.ID)
	if err != nil {
		t.Fatal(err)
	}
	now = viewer.ExpiresAt
	if _, decision := s.VerifyViewer(token); decision != ExpiredToken {
		t.Fatal("token valid at expiry")
	}
	if _, decision := s.VerifySession(cookie); decision != ExpiredToken {
		t.Fatal("session valid at expiry")
	}
	if state, _ := s.ViewerState(); state != StateProtected {
		t.Fatal("expired token must not open access")
	}
	if s.timer != nil {
		s.timer.Stop()
	}
	if err := os.WriteFile(filepath.Join(dir, filename), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	s = Open(dir)
	if _, decision := s.VerifyViewer(token); decision != ServiceUnavailable {
		t.Fatal("corrupt file did not fail closed")
	}
	if err := s.RevokeViewer(viewer.ID); err == nil {
		t.Fatal("revoke accepted on corrupt store")
	}
	if _, _, err := s.AddViewer("recovery"); err != nil {
		t.Fatal(err)
	}
}

func TestUnknownFieldsAndFailedWrites(t *testing.T) {
	dir := t.TempDir()
	s := Open(dir)
	token, _, err := s.AddViewer("one")
	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(dir, filename)
	raw, _ := os.ReadFile(path)
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	fields["future"] = json.RawMessage(`{"enabled":true}`)
	raw, _ = json.Marshal(fields)
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	s = Open(dir)
	if _, _, err := s.AddViewer("two"); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(path)
	if !strings.Contains(string(raw), `"future"`) {
		t.Fatal("unknown field lost")
	}
	s.dir = filepath.Join(dir, "missing")
	if value, _, err := s.AddViewer("three"); err == nil || value != "" {
		t.Fatal("failed write must return an error and no token")
	}
	if _, decision := s.VerifyViewer(token); decision != Allowed {
		t.Fatal("failed write changed in-memory state")
	}
}

func TestViewerLimitAndExpiryNotification(t *testing.T) {
	s := Open(t.TempDir())
	for i := 0; i < 50; i++ {
		if _, _, err := s.AddViewer(fmt.Sprintf("viewer-%d", i)); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := s.AddViewer("one-too-many"); err == nil {
		t.Fatal("51st token accepted")
	}
	fired := make(chan struct{}, 1)
	s.OnChange(func() { fired <- struct{}{} })
	s.mu.Lock()
	s.data.Viewer.Tokens[0].ExpiresAt = time.Now().Add(40 * time.Millisecond)
	s.rescheduleLocked()
	s.mu.Unlock()
	select {
	case <-fired:
	case <-time.After(2 * time.Second):
		t.Fatal("expiry notification did not fire")
	}
	s.mu.Lock()
	if s.timer != nil {
		s.timer.Stop()
	}
	s.mu.Unlock()
}

func TestMissingSecurityDirectoryIsUnavailable(t *testing.T) {
	s := Open(filepath.Join(t.TempDir(), "missing"))
	if state, _ := s.ViewerState(); state != StateUnavailable {
		t.Fatal("missing security directory must fail closed")
	}
}

func TestTokensAreStoredEncryptedWithAKeyOfTheirOwn(t *testing.T) {
	dir, keyDir := t.TempDir(), t.TempDir()
	keyFile := filepath.Join(keyDir, "keys", "video-access.aes")
	s := Open(dir, WithKeyFile(keyFile))
	token, viewer, err := s.AddViewer("OBS")
	if err != nil {
		t.Fatal(err)
	}

	// The access file has the hash and the encrypted value, never the token.
	raw, err := os.ReadFile(filepath.Join(dir, filename))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), token) {
		t.Fatalf("the token is in the access file in clear:\n%s", raw)
	}
	if !strings.Contains(string(raw), `"encrypted": "enc:v1:`) {
		t.Fatalf("the token is not stored encrypted:\n%s", raw)
	}
	// The key is a file of its own, apart from the access file, readable by its owner only.
	info, err := os.Stat(keyFile)
	if err != nil {
		t.Fatalf("no key file: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("key file mode %v, want 0600", info.Mode().Perm())
	}
	if _, err := os.Stat(filepath.Join(dir, keyFilename)); err == nil {
		t.Fatal("the key was kept next to the access file")
	}
	// Two encryptions of one token differ: the nonce is random.
	first, _ := s.seal(token)
	second, _ := s.seal(token)
	if first == second {
		t.Fatal("two encryptions of one token are identical")
	}
	if value, err := Open(dir, WithKeyFile(keyFile)).ViewerToken(viewer.ID); err != nil || value != token {
		t.Fatalf("ViewerToken() after reopen = %q, %v", value, err)
	}
}

func TestATokenWithoutItsKeyStillWorksAndRegeneratingMakesItCopyable(t *testing.T) {
	dir := t.TempDir()
	s := Open(dir, WithKeyFile(filepath.Join(t.TempDir(), "video-access.aes")))
	token, viewer, err := s.AddViewer("OBS")
	if err != nil {
		t.Fatal(err)
	}

	// The access file is copied to another computer: its key is not there.
	moved := Open(dir, WithKeyFile(filepath.Join(t.TempDir(), "video-access.aes")))
	if _, decision := moved.VerifyViewer(token); decision != Allowed {
		t.Fatal("checking a request must not need the key")
	}
	if _, err := moved.ViewerToken(viewer.ID); !errors.Is(err, ErrKeyUnavailable) {
		t.Fatalf("ViewerToken() without the key = %v, want ErrKeyUnavailable", err)
	}
	renewed, renewedViewer, err := moved.RegenerateViewer(viewer.ID)
	if err != nil {
		t.Fatal(err)
	}
	if value, err := moved.ViewerToken(renewedViewer.ID); err != nil || value != renewed {
		t.Fatalf("ViewerToken() after regenerate = %q, %v", value, err)
	}
}

func TestViewerTokensAreKeptEncryptedSoTheirLinksCanBeCopiedAgain(t *testing.T) {
	dir := t.TempDir()
	keyFile := filepath.Join(t.TempDir(), "video-access.aes")
	s := Open(dir, WithKeyFile(keyFile))
	token, viewer, err := s.AddViewer("OBS")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, filename))
	if strings.Contains(string(raw), token) {
		t.Fatalf("the token is in the access file in clear:\n%s", raw)
	}
	reopened := Open(dir, WithKeyFile(keyFile))
	if !reopened.ViewerTokenKept(viewer.ID) {
		t.Fatal("a new token must be kept")
	}
	if value, err := reopened.ViewerToken(viewer.ID); err != nil || value != token {
		t.Fatalf("ViewerToken() after reopen = %q, %v", value, err)
	}
	// Regenerating gives the token a new ID, which ends the old browser sessions.
	renewed, renewedViewer, err := reopened.RegenerateViewer(viewer.ID)
	if err != nil {
		t.Fatal(err)
	}
	if value, err := reopened.ViewerToken(renewedViewer.ID); err != nil || value != renewed || value == token {
		t.Fatalf("ViewerToken() after regenerate = %q, %v", value, err)
	}
	if _, err := reopened.ViewerToken("no-such-id"); err == nil {
		t.Fatal("an unknown token was found")
	}
}

func TestTokensMadeBeforeValuesWereKeptStillWorkAndRegenerateToCopy(t *testing.T) {
	dir := t.TempDir()
	const legacy = "LegacyTok123"
	hash := sha256.Sum256([]byte(legacy))
	id := base64.RawURLEncoding.EncodeToString(make([]byte, 16))
	record := fmt.Sprintf(`{"version":1,"instanceId":"0a0b0c0d","sessionKey":%q,"viewer":{"tokens":[`+
		`{"id":%q,"name":"OBS","hash":%q,"createdAt":"2026-01-01T00:00:00Z","expiresAt":"2099-01-22T00:00:00Z"}]}}`,
		base64.StdEncoding.EncodeToString(make([]byte, 32)), id, hex.EncodeToString(hash[:]))
	if err := os.WriteFile(filepath.Join(dir, filename), []byte(record), 0600); err != nil {
		t.Fatal(err)
	}
	s := Open(dir, WithKeyFile(filepath.Join(t.TempDir(), "video-access.aes")))
	if err := s.LoadError(); err != nil {
		t.Fatalf("a file written before values were kept must still load: %v", err)
	}
	if _, decision := s.VerifyViewer(legacy); decision != Allowed {
		t.Fatal("a token made before values were kept must still be accepted")
	}
	if s.ViewerTokenKept(id) {
		t.Fatal("a legacy token cannot be copied")
	}
	if _, err := s.ViewerToken(id); !errors.Is(err, ErrTokenNotKept) {
		t.Fatalf("ViewerToken() of a legacy token = %v, want ErrTokenNotKept", err)
	}
	renewed, renewedViewer, err := s.RegenerateViewer(id)
	if err != nil {
		t.Fatal(err)
	}
	if value, err := s.ViewerToken(renewedViewer.ID); err != nil || value != renewed {
		t.Fatalf("after regenerate ViewerToken() = %q, %v", value, err)
	}
}
