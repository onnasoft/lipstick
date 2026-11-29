package admin

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/OnnaSoft/lipstick/server/auth"
)

type fakeConsole struct {
	users    map[string]string // username -> role
	disabled map[string]bool
	reset    map[string]string
	active   map[string]bool // second factor confirmed
}

// testSecret is the authenticator secret every fake setup gives out.
const testSecret = "JBSWY3DPEHPK3PXP"

func newFakeConsole() *fakeConsole {
	return &fakeConsole{users: map[string]string{}, disabled: map[string]bool{}, reset: map[string]string{}, active: map[string]bool{}}
}

func (f *fakeConsole) BeginTwoFactorSetup(username string) (string, string, error) {
	if _, ok := f.users[username]; !ok {
		return "", "", auth.ErrAdminUserNotFound
	}
	return testSecret, "otpauth://totp/Lipstick:" + username + "?secret=" + testSecret, nil
}

func (f *fakeConsole) ConfirmTwoFactor(username, code string) ([]string, error) {
	want, _ := auth.TOTPCode(testSecret, time.Now())
	if code != want {
		return nil, auth.ErrInvalidCode
	}
	f.active[username] = true
	codes := make([]string, 10)
	for i := range codes {
		codes[i] = fmt.Sprintf("REC%02d-CODES", i)
	}
	return codes, nil
}

func (f *fakeConsole) ResetTwoFactor(username string) error {
	if _, ok := f.users[username]; !ok {
		return auth.ErrAdminUserNotFound
	}
	delete(f.active, username)
	return nil
}

func (f *fakeConsole) DeleteUnenrolledAdminUser(username string) error {
	if f.active[username] {
		return errors.New("has its second factor")
	}
	delete(f.users, username)
	return nil
}

// consoleAnswers answers the password prompts in order, and the authenticator prompt with the code of
// the test secret now, as an authenticator app would.
func consoleAnswers(passwords ...string) func(string) (string, error) {
	return func(prompt string) (string, error) {
		if strings.HasPrefix(prompt, "Code") {
			code, _ := auth.TOTPCode(testSecret, time.Now())
			return code, nil
		}
		p := passwords[0]
		passwords = passwords[1:]
		return p, nil
	}
}

func (f *fakeConsole) CreateAdminUser(username, password, role string) error {
	if _, ok := f.users[username]; ok {
		return auth.ErrAdminUserExists
	}
	f.users[username] = role
	return nil
}
func (f *fakeConsole) ResetAdminPassword(username, password string) error {
	if _, ok := f.users[username]; !ok {
		return auth.ErrAdminUserNotFound
	}
	f.reset[username] = password
	return nil
}
func (f *fakeConsole) SetAdminDisabled(username string, disabled bool) error {
	if _, ok := f.users[username]; !ok {
		return auth.ErrAdminUserNotFound
	}
	f.disabled[username] = disabled
	return nil
}
func (f *fakeConsole) ListAdminUsers() ([]auth.AdminInfo, error) {
	var out []auth.AdminInfo
	for u, r := range f.users {
		out = append(out, auth.AdminInfo{Username: u, Role: r, Disabled: f.disabled[u]})
	}
	return out, nil
}

// typed returns a reader that answers the given passwords in order.
func typed(passwords ...string) func(string) (string, error) {
	return func(string) (string, error) {
		p := passwords[0]
		passwords = passwords[1:]
		return p, nil
	}
}

func runConsole(store consoleStore, readPassword func(string) (string, error), args ...string) (int, string, string) {
	var out, errOut bytes.Buffer
	code := RunConsole(store, args, readPassword, &out, &errOut)
	return code, out.String(), errOut.String()
}

const console12 = "correct-horse-battery"

func TestConsoleCreatesAnAdminWithTwoMatchingPasswords(t *testing.T) {
	f := newFakeConsole()
	code, out, _ := runConsole(f, consoleAnswers(console12, console12), "create", "-username", "jtorres")
	if code != 0 || f.users["jtorres"] != auth.RoleSuperuser || !f.active["jtorres"] {
		t.Fatalf("create: code %d users %v active %v", code, f.users, f.active)
	}
	if !strings.Contains(out, "created admin account") || !strings.Contains(out, "REC00-CODES") {
		t.Fatalf("output %q", out)
	}
}

// A superuser created in the console is not created unless its authenticator is confirmed: when the
// codes are wrong, the account is removed.
func TestConsoleRemovesSuperuserWhoseSetupIsNotConfirmed(t *testing.T) {
	f := newFakeConsole()
	wrong := func(prompt string) (string, error) {
		if strings.HasPrefix(prompt, "Code") {
			return "000000", nil
		}
		return console12, nil
	}
	code, _, errOut := runConsole(f, wrong, "create", "-username", "jtorres")
	if code == 0 || len(f.users) != 0 || !strings.Contains(errOut, "not created") {
		t.Fatalf("unconfirmed superuser: code %d users %v err %q", code, f.users, errOut)
	}
}

// An operator has no authenticator to set up, so the console creates it as before.
func TestConsoleOperatorNeedsNoCode(t *testing.T) {
	f := newFakeConsole()
	code, _, _ := runConsole(f, typed(console12, console12), "create", "-username", "ops", "-role", auth.RoleOperator)
	if code != 0 || f.users["ops"] != auth.RoleOperator || f.active["ops"] {
		t.Fatalf("operator: code %d users %v", code, f.users)
	}
}

// reset-2fa removes the factor; the account must set it up again.
func TestConsoleResetTwoFactor(t *testing.T) {
	f := newFakeConsole()
	runConsole(f, consoleAnswers(console12, console12), "create", "-username", "jtorres")
	code, out, _ := runConsole(f, typed(), "reset-2fa", "-username", "jtorres")
	if code != 0 || f.active["jtorres"] || !strings.Contains(out, "sets it up again") {
		t.Fatalf("reset-2fa: code %d active %v out %q", code, f.active, out)
	}
}

func TestConsoleRefusesMismatchedPasswords(t *testing.T) {
	f := newFakeConsole()
	code, _, errOut := runConsole(f, typed(console12, "different-password-x"), "create", "-username", "jtorres")
	if code == 0 || len(f.users) != 0 || !strings.Contains(errOut, "do not match") {
		t.Fatalf("mismatch: code %d err %q users %v", code, errOut, f.users)
	}
}

func TestConsoleRefusesShortPassword(t *testing.T) {
	f := newFakeConsole()
	code, _, errOut := runConsole(f, typed("short", "short"), "create", "-username", "jtorres")
	if code == 0 || !strings.Contains(errOut, "at least 12") {
		t.Fatalf("short: code %d err %q", code, errOut)
	}
}

func TestConsoleNeedsUsernameAndKnownCommand(t *testing.T) {
	f := newFakeConsole()
	if code, _, _ := runConsole(f, typed(), "create"); code != 2 {
		t.Fatalf("missing username: %d", code)
	}
	if code, _, errOut := runConsole(f, typed(), "launch"); code != 2 || !strings.Contains(errOut, "unknown command") {
		t.Fatalf("unknown command: %d %q", code, errOut)
	}
	if code, _, _ := runConsole(f, typed()); code != 2 {
		t.Fatalf("no command: %d", code)
	}
}

func TestConsoleResetsPasswordAndTogglesAccess(t *testing.T) {
	f := newFakeConsole()
	f.users["jtorres"] = auth.RoleSuperuser
	if code, _, _ := runConsole(f, typed(console12, console12), "reset-password", "-username", "jtorres"); code != 0 || f.reset["jtorres"] != console12 {
		t.Fatalf("reset: %d %v", code, f.reset)
	}
	if code, out, _ := runConsole(f, typed(), "disable", "-username", "jtorres"); code != 0 || !f.disabled["jtorres"] || !strings.Contains(out, "disabled") {
		t.Fatalf("disable: %d %q", code, out)
	}
	if code, _, _ := runConsole(f, typed(), "enable", "-username", "jtorres"); code != 0 || f.disabled["jtorres"] {
		t.Fatalf("enable: %d", code)
	}
	if code, _, errOut := runConsole(f, typed(), "disable", "-username", "ghost"); code != 1 || !strings.Contains(errOut, "not found") {
		t.Fatalf("unknown account: %d %q", code, errOut)
	}
}

func TestConsoleListShowsAccountsWithoutSecrets(t *testing.T) {
	f := newFakeConsole()
	f.users["jtorres"] = auth.RoleOperator
	_, out, _ := runConsole(f, typed(), "list")
	if !strings.Contains(out, "jtorres") || !strings.Contains(out, "operator") || strings.Contains(out, console12) {
		t.Fatalf("list %q", out)
	}
}

func TestConsoleStopsWhenPasswordCannotBeRead(t *testing.T) {
	f := newFakeConsole()
	failing := func(string) (string, error) { return "", errors.New("no terminal") }
	if code, _, errOut := runConsole(f, failing, "create", "-username", "jtorres"); code == 0 || !strings.Contains(errOut, "no terminal") {
		t.Fatalf("no terminal: %d %q", code, errOut)
	}
	if len(f.users) != 0 {
		t.Fatal("account created without a password")
	}
}
