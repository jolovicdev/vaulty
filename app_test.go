package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jolovicdev/vaulty/internal/qr"
	"github.com/jolovicdev/vaulty/internal/settings"
	"github.com/jolovicdev/vaulty/internal/vault"
)

// newTestApp builds an App with its settings in a temp dir, so a test never
// touches the real config file.
func newTestApp(t *testing.T, idleSeconds int) *App {
	t.Helper()
	store := settings.NewStoreAt(filepath.Join(t.TempDir(), "settings.json"))
	prefs := settings.Default()
	prefs.IdleLockSeconds = idleSeconds
	if err := store.Save(prefs); err != nil {
		t.Fatal(err)
	}

	a := NewApp()
	a.store = store
	a.cached = store.Load()
	return a
}

// openTestVault creates a vault the App can hold, without going through the
// Unlock binding, which would also write to the recent list. It returns the
// id of an entry that has a TOTP secret, because a binding that fails never
// reaches the idle timer and so would not exercise the polling path.
func openTestVault(t *testing.T, a *App) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "idle.kdbx")
	v, err := vault.Create(path, vault.Credentials{Password: "master"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(v.Close)

	id, err := v.Add(vault.Draft{
		Title:    "Has A Code",
		Password: "p",
		TOTPSeed: "otpauth://totp/Test?secret=JBSWY3DPEHPK3PXP",
	})
	if err != nil {
		t.Fatal(err)
	}

	a.mu.Lock()
	a.v = v
	a.mu.Unlock()
	a.Touch()
	return id
}

// TestPolledBindingsDoNotDeferTheAutoLock checks that only real input puts
// off the idle lock. A selected entry refreshes its one-time code every
// period; if that counted as activity, the vault would never lock while such
// an entry was on screen.
func TestPolledBindingsDoNotDeferTheAutoLock(t *testing.T) {
	// The settings floor is 30s, so drive the timer directly rather than
	// waiting for a real idle period.
	const idle = 40 * time.Millisecond

	cases := []struct {
		name string
		// call returns the binding's error so the test can confirm the call
		// actually worked while the vault was still open. A binding that
		// fails never reaches the idle timer, and a test built on a failing
		// call would pass whatever the timer did.
		call       func(a *App, id string) error
		wantLocked bool
	}{
		{
			name:       "no call at all",
			call:       func(*App, string) error { return nil },
			wantLocked: true,
		},
		{
			name: "TOTP polling",
			call: func(a *App, id string) error {
				_, err := a.TOTP(id)
				return err
			},
			wantLocked: true,
		},
		{
			name: "Status polling",
			call: func(a *App, _ string) error {
				a.Status()
				return nil
			},
			wantLocked: true,
		},
		{
			name: "real activity",
			call: func(a *App, _ string) error {
				a.Touch()
				return nil
			},
			wantLocked: false,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a := newTestApp(t, 300)
			id := openTestVault(t, a)

			// The call has to work while the vault is open, or the polling
			// it stands for is never actually performed below.
			if err := c.call(a, id); err != nil {
				t.Fatalf("the polled call failed, so this test would prove nothing: %v", err)
			}

			// Re-arm with the short interval the test needs.
			a.mu.Lock()
			if a.idle != nil {
				a.idle.Stop()
			}
			a.idle = time.AfterFunc(idle, a.Lock)
			a.mu.Unlock()

			// Poll across the deadline the way the frontend would.
			for i := 0; i < 3; i++ {
				time.Sleep(idle / 2)
				_ = c.call(a, id)
			}

			if got := a.Status().Unlocked; got == c.wantLocked {
				t.Errorf("Unlocked = %v after polling, want %v", got, !c.wantLocked)
			}
		})
	}
}

// TestLockDropsTheVault checks what a lock leaves behind: no vault to read
// and no path to report.
func TestLockDropsTheVault(t *testing.T) {
	a := newTestApp(t, 300)
	openTestVault(t, a)

	if !a.Status().Unlocked {
		t.Fatal("vault is not unlocked before the test starts")
	}
	a.Lock()

	got := a.Status()
	if got.Unlocked {
		t.Error("Unlocked = true after Lock")
	}
	if got.Path != "" {
		t.Errorf("Path = %q after Lock, want empty", got.Path)
	}
	if _, err := a.List(vault.ListOptions{}); err == nil {
		t.Error("List succeeded after Lock")
	}
	if _, err := a.Reveal("any", "Password"); err == nil {
		t.Error("Reveal succeeded after Lock")
	}
}

// TestBeforeCloseNeverTrapsTheWindow pins the rule that makes the window
// always closable: beforeClose blocks only while there is something to lose,
// and answering the question always lets the next close through.
//
// Getting this wrong is unrecoverable from inside the app, which is why the
// no-frontend case is covered too.
func TestBeforeCloseNeverTrapsTheWindow(t *testing.T) {
	t.Run("no vault open", func(t *testing.T) {
		a := newTestApp(t, 300)
		if a.hasUnsavedWork() {
			t.Error("reported unsaved work with no vault open")
		}
	})

	t.Run("vault open with nothing unsaved", func(t *testing.T) {
		a := newTestApp(t, 300)
		openTestVault(t, a)
		// Create wrote the file on the way out, and nothing changed since.
		if err := a.Save(); err != nil {
			t.Fatal(err)
		}
		if a.hasUnsavedWork() {
			t.Error("reported unsaved work on a clean vault")
		}
	})

	t.Run("unsaved work blocks once, then the answer lets it through", func(t *testing.T) {
		a := newTestApp(t, 300)
		openTestVault(t, a)
		// Writes autosave, so the only way work stays unsaved is an
		// autosave that was refused because the file changed underneath.
		holdAnEditBackFromDisk(t, a)
		if !a.Status().Dirty {
			t.Fatal("the vault is not dirty after a refused autosave")
		}
		if !a.hasUnsavedWork() {
			t.Fatal("the close would have gone through with unsaved work")
		}

		// Answering the question sets the flag that releases the next
		// close. runtime.Quit needs a live frontend, so the flag is set
		// here the way ConfirmQuit sets it.
		a.mu.Lock()
		a.quitting = true
		a.mu.Unlock()

		if a.hasUnsavedWork() {
			t.Error("still blocking after the question was answered")
		}
	})

	// Without a frontend there is nobody to answer the question, so
	// blocking would strand the user. This is the case the guard covers.
	t.Run("no frontend lets the close through", func(t *testing.T) {
		a := newTestApp(t, 300)
		openTestVault(t, a)
		holdAnEditBackFromDisk(t, a)
		if a.beforeClose(context.Background()) {
			t.Error("beforeClose blocked with no frontend to ask")
		}
	})
}

// holdAnEditBackFromDisk leaves the session holding a change that is not on
// disk, which since autosave is the conflict case and nothing else: another
// writer touches the file, so the save behind the next write is refused.
func holdAnEditBackFromDisk(t *testing.T, a *App) {
	t.Helper()
	if err := a.Save(); err != nil {
		t.Fatal(err)
	}
	path := a.Status().Path
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	future := fi.ModTime().Add(2 * time.Second)
	if err := os.Chtimes(path, future, future); err != nil {
		t.Fatal(err)
	}
	if _, err := a.AddEntry(vault.Draft{Title: "Held", Password: "p"}); err != nil {
		t.Fatalf("AddEntry: %v", err)
	}
}

// TestWritesAutosave pins the behaviour behind dropping the Save button:
// every binding that changes the vault leaves the file on disk up to date,
// so there is no window in which work exists only in memory.
func TestWritesAutosave(t *testing.T) {
	a := newTestApp(t, 300)
	id := openTestVault(t, a)

	// openTestVault adds an entry directly through the vault package, so
	// start from a known saved state.
	if err := a.Save(); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name  string
		write func(t *testing.T) error
	}{
		{"AddEntry", func(*testing.T) error {
			_, err := a.AddEntry(vault.Draft{Title: "Added", Password: "p"})
			return err
		}},
		{"UpdateEntry", func(*testing.T) error {
			return a.UpdateEntry(id, vault.Draft{Title: "Renamed", Password: "p2"})
		}},
		{"AddGroup", func(*testing.T) error {
			_, err := a.AddGroup("", "Servers")
			return err
		}},
		{"DeleteEntry", func(*testing.T) error { return a.DeleteEntry(id) }},
		{"EmptyRecycleBin", func(*testing.T) error { return a.EmptyRecycleBin() }},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if err := c.write(t); err != nil {
				t.Fatalf("%s: %v", c.name, err)
			}
			if a.Status().Dirty {
				t.Errorf("%s left unsaved changes behind", c.name)
			}
		})
	}
}

// TestAutosaveKeepsTheEditWhenTheFileChanged is the conflict path. The edit
// must survive in memory and the file must be left alone, because the
// alternative is losing whichever side the app decided to drop.
func TestAutosaveKeepsTheEditWhenTheFileChanged(t *testing.T) {
	a := newTestApp(t, 300)
	openTestVault(t, a)
	if err := a.Save(); err != nil {
		t.Fatal(err)
	}

	path := a.Status().Path
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	// Another writer touches the file.
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	future := fi.ModTime().Add(2 * time.Second)
	if err := os.Chtimes(path, future, future); err != nil {
		t.Fatal(err)
	}

	// The write succeeds and the autosave behind it does not.
	if _, err := a.AddEntry(vault.Draft{Title: "Held In Memory", Password: "p"}); err != nil {
		t.Fatalf("AddEntry reported an error for a conflict it should hold: %v", err)
	}

	if !a.Status().Dirty {
		t.Error("the edit was not kept after the failed autosave")
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Error("the autosave overwrote a file that had changed on disk")
	}

	// The entry is still there to be saved once the conflict is resolved.
	list, err := a.List(vault.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, m := range list {
		if m.Title == "Held In Memory" {
			found = true
		}
	}
	if !found {
		t.Error("the edit is gone from the session as well as from the file")
	}
}

// TestImportFileDoesNotSave covers the import dialog's order: ImportFile
// adds the entries, then the dialog calls Save and shows its error itself.
// An autosave here would hand a conflict to the conflict dialog, which
// closes the import dialog before it says what happened.
func TestImportFileDoesNotSave(t *testing.T) {
	a := newTestApp(t, 300)
	openTestVault(t, a)
	if err := a.Save(); err != nil {
		t.Fatal(err)
	}
	if err := a.ImportFile(writeExport(t)); err != nil {
		t.Fatal(err)
	}
	if !a.Status().Dirty {
		t.Error("ImportFile saved; the dialog saves after it")
	}
	if n := importGroups(t, a); n != 1 {
		t.Errorf("%d import groups, want 1", n)
	}
}

// writeExport writes a one-entry Bitwarden export and returns its path.
func writeExport(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "bitwarden.json")
	export := `{"encrypted": false, "items": [{"type": 1, "name": "Imported", "login": {"password": "p"}}]}`
	if err := os.WriteFile(path, []byte(export), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func importGroups(t *testing.T, a *App) int {
	t.Helper()
	groups, err := a.Groups()
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, g := range groups[0].Children {
		if g.Name == importGroup("Bitwarden") {
			n++
		}
	}
	return n
}

// TestBrowserURLGivesABareAddressAScheme covers entries that store an
// address the way people type one. Wails refuses a URL with no scheme and
// only logs the refusal, so without this the Open URL action does nothing.
func TestBrowserURLGivesABareAddressAScheme(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{"github.com", "https://github.com"},
		{"  github.com/login ", "https://github.com/login"},
		{"nas.local:5001", "https://nas.local:5001"},
		{"localhost:8080/login", "https://localhost:8080/login"},
		{"login.example.com/auth?next=https://app.example.com", "https://login.example.com/auth?next=https://app.example.com"},
		{"https://github.com", "https://github.com"},
		{"http://intranet/login", "http://intranet/login"},
	}
	for _, c := range cases {
		got, err := browserURL(c.raw)
		if err != nil || got != c.want {
			t.Errorf("browserURL(%q) = %q, %v, want %q", c.raw, got, err, c.want)
		}
	}
}

// TestBrowserURLRefusesOtherSchemes covers a vault from someone else: the
// system opener runs whatever handler a scheme maps to, and a file URL can
// name a program on disk.
func TestBrowserURLRefusesOtherSchemes(t *testing.T) {
	for _, raw := range []string{
		"",
		"   ",
		"file:///usr/bin/xterm",
		"FILE:///etc/passwd",
		"file:/etc/passwd",
		"smb://server/share",
		"javascript://alert(1)",
		"javascript:alert(1)",
		"https://",
	} {
		if got, err := browserURL(raw); err == nil {
			t.Errorf("browserURL(%q) = %q, want an error", raw, got)
		}
	}
}

// TestStaleIdleTimerLeavesANewSessionOpen covers an idle timer that fired
// while another vault was being opened. Stopping a timer does not recall a
// callback already running, so the callback has to check the session it
// was armed for is still the open one.
func TestStaleIdleTimerLeavesANewSessionOpen(t *testing.T) {
	a := newTestApp(t, 60)
	openTestVault(t, a)
	a.mu.Lock()
	old := a.v
	a.mu.Unlock()

	openTestVault(t, a)
	a.lockIf(old)

	if !a.Status().Unlocked {
		t.Error("a timer armed for the previous vault locked the new one")
	}
}

// TestSaveSettingsPreservesRecentVaults covers saving preferences from a
// frontend holding settings loaded before a vault was created or unlocked.
func TestSaveSettingsPreservesRecentVaults(t *testing.T) {
	a := newTestApp(t, 300)
	stale := a.LoadSettings()

	vaultPath := filepath.Join(t.TempDir(), "fresh.kdbx")
	if _, err := a.CreateVault(vaultPath, "master", ""); err != nil {
		t.Fatal(err)
	}
	defer a.Lock()

	stale.Theme = settings.ThemeLight
	if err := a.SaveSettings(stale); err != nil {
		t.Fatal(err)
	}

	got := a.LoadSettings()
	if len(got.Recent) != 1 || got.Recent[0].Path != vaultPath {
		t.Errorf("Recent = %+v, want [%s]", got.Recent, vaultPath)
	}
	if got.Theme != settings.ThemeLight {
		t.Errorf("Theme = %q, want light", got.Theme)
	}
}

func TestTOTPQRExportAndImportRoundTrip(t *testing.T) {
	a := newTestApp(t, 300)
	id := openTestVault(t, a)

	dataURI, err := a.TOTPQR(id)
	if err != nil {
		t.Fatalf("TOTPQR: %v", err)
	}
	if !strings.HasPrefix(dataURI, "data:image/svg+xml;base64,") {
		t.Fatalf("unexpected data URI prefix: %.40q", dataURI)
	}

	const wantURI = "otpauth://totp/Test?secret=JBSWY3DPEHPK3PXP"
	m, err := qr.Encode(wantURI)
	if err != nil {
		t.Fatal(err)
	}
	const scale, margin = 4, 4
	dim := (m.Size + 2*margin) * scale
	img := image.NewGray(image.Rect(0, 0, dim, dim))
	for y := 0; y < dim; y++ {
		for x := 0; x < dim; x++ {
			img.SetGray(x, y, color.Gray{Y: 255})
		}
	}
	for my := 0; my < m.Size; my++ {
		for mx := 0; mx < m.Size; mx++ {
			if !m.At(mx, my) {
				continue
			}
			for dy := 0; dy < scale; dy++ {
				for dx := 0; dx < scale; dx++ {
					img.SetGray((mx+margin)*scale+dx, (my+margin)*scale+dy, color.Gray{Y: 0})
				}
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}

	// DecodeQRFile path.
	imgPath := filepath.Join(t.TempDir(), "totp.png")
	if err := os.WriteFile(imgPath, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	gotFile, err := a.DecodeQRFile(imgPath)
	if err != nil || gotFile != wantURI {
		t.Errorf("DecodeQRFile = %q, %v, want %q", gotFile, err, wantURI)
	}

	// DecodeQRBytes path (clipboard paste).
	gotBytes, err := a.DecodeQRBytes("data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes()))
	if err != nil || gotBytes != wantURI {
		t.Errorf("DecodeQRBytes = %q, %v, want %q", gotBytes, err, wantURI)
	}
}

// copyKeyFile puts a copy of the fixture key file in a temp dir of its own,
// standing in for a USB drive the test can pull by deleting the file.
func copyKeyFile(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("internal", "vault", "testdata", "key.keyx"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "key.keyx")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// newKeyFileApp returns an App that checks its key file every few
// milliseconds, so a test does not wait out the real one second interval.
func newKeyFileApp(t *testing.T) *App {
	t.Helper()
	a := newTestApp(t, 300)
	a.keyPoll = 5 * time.Millisecond
	t.Cleanup(a.Lock)
	return a
}

// createWithKeyFile makes and opens a vault that needs keyFile as well as a
// password, and returns its path.
func createWithKeyFile(t *testing.T, a *App, keyFile string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "keyed.kdbx")
	if _, err := a.CreateVault(path, "master", keyFile); err != nil {
		t.Fatal(err)
	}
	return path
}

// waitForLock polls Status until the vault locks or the deadline passes, and
// reports whether it locked.
func waitForLock(a *App, within time.Duration) bool {
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		if !a.Status().Unlocked {
			return true
		}
		time.Sleep(2 * time.Millisecond)
	}
	return !a.Status().Unlocked
}

func TestRemovingTheKeyFileLocksTheVault(t *testing.T) {
	a := newKeyFileApp(t)
	keyFile := copyKeyFile(t)
	createWithKeyFile(t, a, keyFile)

	if err := os.Remove(keyFile); err != nil {
		t.Fatal(err)
	}
	if !waitForLock(a, 2*time.Second) {
		t.Fatal("the vault stayed unlocked after its key file was removed")
	}
	if got := a.Status().LockReason; got != lockReasonKeyFile {
		t.Errorf("LockReason = %q, want %q", got, lockReasonKeyFile)
	}
	if _, err := a.List(vault.ListOptions{}); err == nil {
		t.Error("List succeeded after the key file lock")
	}
}

func TestKeyFileRemovalIsIgnoredWhenTurnedOff(t *testing.T) {
	a := newKeyFileApp(t)
	prefs := a.LoadSettings()
	prefs.LockOnKeyFileRemoval = false
	if err := a.SaveSettings(prefs); err != nil {
		t.Fatal(err)
	}
	keyFile := copyKeyFile(t)
	createWithKeyFile(t, a, keyFile)

	if err := os.Remove(keyFile); err != nil {
		t.Fatal(err)
	}
	if waitForLock(a, 100*time.Millisecond) {
		t.Fatal("the vault locked with the setting turned off")
	}

	// Turning the setting on applies to the vault already open.
	prefs.LockOnKeyFileRemoval = true
	if err := a.SaveSettings(prefs); err != nil {
		t.Fatal(err)
	}
	if !waitForLock(a, 2*time.Second) {
		t.Fatal("turning the setting on did not lock a vault whose key file is gone")
	}
}

// TestUnlockClearsTheKeyFileLockReason covers putting the drive back: the
// notice belongs to the lock that caused it, and the new session is watched
// again from the start.
func TestUnlockClearsTheKeyFileLockReason(t *testing.T) {
	a := newKeyFileApp(t)
	keyFile := copyKeyFile(t)
	path := createWithKeyFile(t, a, keyFile)
	data, err := os.ReadFile(keyFile)
	if err != nil {
		t.Fatal(err)
	}

	if err := os.Remove(keyFile); err != nil {
		t.Fatal(err)
	}
	if !waitForLock(a, 2*time.Second) {
		t.Fatal("the vault stayed unlocked after its key file was removed")
	}

	if err := os.WriteFile(keyFile, data, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := a.Unlock(path, "master", keyFile)
	if err != nil {
		t.Fatal(err)
	}
	if got.LockReason != "" {
		t.Errorf("LockReason = %q after unlocking, want empty", got.LockReason)
	}
	if waitForLock(a, 50*time.Millisecond) {
		t.Fatal("the vault locked again with its key file in place")
	}

	if err := os.Remove(keyFile); err != nil {
		t.Fatal(err)
	}
	if !waitForLock(a, 2*time.Second) {
		t.Error("the second session was not watched")
	}
}

func TestManualLockHasNoReason(t *testing.T) {
	a := newKeyFileApp(t)
	createWithKeyFile(t, a, copyKeyFile(t))

	a.Lock()
	if got := a.Status().LockReason; got != "" {
		t.Errorf("LockReason = %q after Lock, want empty", got)
	}
}

// TestChangingTheKeyFileMovesTheWatch checks that after a key file change the
// old file can go without locking, because the vault no longer opens with
// it, while removing the new one locks.
func TestChangingTheKeyFileMovesTheWatch(t *testing.T) {
	a := newKeyFileApp(t)
	oldKey := copyKeyFile(t)
	createWithKeyFile(t, a, oldKey)
	newKey := copyKeyFile(t)

	if err := a.ChangeCredentials("master", newKey); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(oldKey); err != nil {
		t.Fatal(err)
	}
	if waitForLock(a, 100*time.Millisecond) {
		t.Fatal("removing the replaced key file locked the vault")
	}

	if err := os.Remove(newKey); err != nil {
		t.Fatal(err)
	}
	if !waitForLock(a, 2*time.Second) {
		t.Error("removing the current key file did not lock the vault")
	}
}

func TestDroppingTheKeyFileStopsTheWatch(t *testing.T) {
	a := newKeyFileApp(t)
	createWithKeyFile(t, a, copyKeyFile(t))

	if err := a.ChangeCredentials("master", ""); err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	watching := a.keyStop != nil
	a.mu.Unlock()
	if watching {
		t.Error("a vault without a key file is still being watched")
	}
}

// TestKeyFileWatchFromAnEarlierVaultLeavesTheNewOneOpen mirrors the stale idle
// timer case: a watch that was already past its check when another vault
// opened must not lock that vault.
func TestKeyFileWatchFromAnEarlierVaultLeavesTheNewOneOpen(t *testing.T) {
	a := newKeyFileApp(t)
	createWithKeyFile(t, a, copyKeyFile(t))
	a.mu.Lock()
	stale := a.keyStop
	a.mu.Unlock()

	createWithKeyFile(t, a, copyKeyFile(t))
	a.lockForKeyFile(stale)

	if !a.Status().Unlocked {
		t.Error("a watch armed for the previous vault locked the new one")
	}
}

func TestVaultWithoutAKeyFileIsNotWatched(t *testing.T) {
	a := newKeyFileApp(t)
	path := filepath.Join(t.TempDir(), "plain.kdbx")
	if _, err := a.CreateVault(path, "master", ""); err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	watching := a.keyStop != nil
	a.mu.Unlock()
	if watching {
		t.Error("a vault opened without a key file is being watched")
	}
}

func TestKeyFilePresent(t *testing.T) {
	a := newTestApp(t, 300)
	keyFile := copyKeyFile(t)
	if !a.KeyFilePresent(keyFile) {
		t.Error("KeyFilePresent = false for a file that exists")
	}
	if a.KeyFilePresent(filepath.Join(t.TempDir(), "missing.keyx")) {
		t.Error("KeyFilePresent = true for a missing file")
	}
	if a.KeyFilePresent("") {
		t.Error("KeyFilePresent = true for an empty path")
	}
}
