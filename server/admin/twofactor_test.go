package admin

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/OnnaSoft/lipstick/server/auth"
	"github.com/OnnaSoft/lipstick/server/db"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

const twoFactorPassword = "correct-horse-battery"

// newRealAdmin is an admin server on a real account store, so the whole login is exercised.
func newRealAdmin(t *testing.T) (*Admin, *gorm.DB) {
	t.Helper()
	conn, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "tf.db")), &gorm.Config{Logger: gormlogger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.AutoMigrate(&db.AdminUser{}, &db.AdminSession{}, &db.AdminLoginFailure{}, &db.AdminRecoveryCode{}); err != nil {
		t.Fatal(err)
	}
	a := &Admin{store: auth.NewAdminStore(conn)}
	a.SetAudit(newMemAudit())
	configureRouter(a)
	return a, conn
}

func jsonOf(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("not JSON: %s", rec.Body.Bytes())
	}
	return m
}

func bearer(token string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + token}
}

func postJSON(a *Admin, path, body string, headers map[string]string) *httptest.ResponseRecorder {
	return request(a, http.MethodPost, path, body, headers)
}

// A superuser with an active authenticator: the password gives a second-factor step only, which
// opens nothing but that step; the code completes the login into a full session, once.
func TestSuperuserLoginNeedsTheSecondFactor(t *testing.T) {
	a, _ := newRealAdmin(t)
	store := a.store
	if err := store.CreateAdminUser("boss", twoFactorPassword, auth.RoleSuperuser); err != nil {
		t.Fatal(err)
	}
	secret, _, err := store.BeginTwoFactorSetup("boss")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ConfirmTwoFactor("boss", mustCode(t, secret, 0)); err != nil {
		t.Fatal(err)
	}

	rec := postLogin(a, `{"username":"boss","password":"`+twoFactorPassword+`"}`)
	body := jsonOf(t, rec)
	if rec.Code != http.StatusOK || body["step"] != "second_factor" {
		t.Fatalf("password only: %d %v, want step second_factor", rec.Code, body)
	}
	pending, _ := body["token"].(string)

	if r := request(a, http.MethodGet, "/stats", "", bearer(pending)); r.Code != http.StatusUnauthorized {
		t.Fatalf("a pending token reached /stats: %d", r.Code)
	}
	if r := request(a, http.MethodPost, "/account/2fa/enroll/start", "", bearer(pending)); r.Code != http.StatusUnauthorized {
		t.Fatalf("a second-factor token reached the enrollment: %d", r.Code)
	}

	r := postJSON(a, "/login/second-factor", `{"code":"`+mustCode(t, secret, 1)+`"}`, bearer(pending))
	if r.Code != http.StatusOK {
		t.Fatalf("right code: %d %s", r.Code, r.Body.Bytes())
	}
	full, _ := jsonOf(t, r)["token"].(string)
	if full == "" {
		t.Fatal("no full session after the code")
	}
	if s := request(a, http.MethodGet, "/stats", "", bearer(full)); s.Code != http.StatusOK {
		t.Fatalf("the full session cannot reach /stats: %d", s.Code)
	}
	if again := postJSON(a, "/login/second-factor", `{"code":"`+mustCode(t, secret, 2)+`"}`, bearer(pending)); again.Code != http.StatusUnauthorized {
		t.Fatalf("the pending token worked twice: %d", again.Code)
	}
}

// A superuser without an authenticator enrolls on first login: the password gives an enrollment step,
// the secret is made, the first code activates it and returns the recovery codes, and the login completes.
func TestFirstLoginEnrollsTheSecondFactor(t *testing.T) {
	a, _ := newRealAdmin(t)
	if err := a.store.CreateAdminUser("newbie", twoFactorPassword, auth.RoleSuperuser); err != nil {
		t.Fatal(err)
	}
	rec := postLogin(a, `{"username":"newbie","password":"`+twoFactorPassword+`"}`)
	body := jsonOf(t, rec)
	if body["step"] != "enroll" {
		t.Fatalf("first login: %v, want step enroll", body)
	}
	enroll, _ := body["token"].(string)
	if s := request(a, http.MethodGet, "/stats", "", bearer(enroll)); s.Code != http.StatusUnauthorized {
		t.Fatalf("an enrollment token reached /stats: %d", s.Code)
	}

	start := postJSON(a, "/account/2fa/enroll/start", "", bearer(enroll))
	if start.Code != http.StatusOK {
		t.Fatalf("start: %d %s", start.Code, start.Body.Bytes())
	}
	secret, _ := jsonOf(t, start)["secret"].(string)
	if secret == "" {
		t.Fatal("no secret")
	}

	if bad := postJSON(a, "/account/2fa/enroll/confirm", `{"code":"000000"}`, bearer(enroll)); bad.Code != http.StatusUnauthorized {
		t.Fatalf("a wrong code confirmed the setup: %d", bad.Code)
	}
	done := postJSON(a, "/account/2fa/enroll/confirm", `{"code":"`+mustCode(t, secret, 0)+`"}`, bearer(enroll))
	if done.Code != http.StatusOK {
		t.Fatalf("confirm: %d %s", done.Code, done.Body.Bytes())
	}
	res := jsonOf(t, done)
	codes, _ := res["recoveryCodes"].([]any)
	if len(codes) != 10 {
		t.Fatalf("%d recovery codes shown, want 10", len(codes))
	}
	full, _ := res["token"].(string)
	if s := request(a, http.MethodGet, "/stats", "", bearer(full)); s.Code != http.StatusOK {
		t.Fatalf("the new full session cannot reach /stats: %d", s.Code)
	}
	if reuse := postJSON(a, "/account/2fa/enroll/confirm", `{"code":"`+mustCode(t, secret, 1)+`"}`, bearer(enroll)); reuse.Code != http.StatusUnauthorized {
		t.Fatalf("the enrollment token worked after it was used: %d", reuse.Code)
	}
}

// A recovery code completes a second-factor login, once.
func TestRecoveryCodeCompletesTheLoginOnce(t *testing.T) {
	a, _ := newRealAdmin(t)
	store := a.store
	if err := store.CreateAdminUser("rescue", twoFactorPassword, auth.RoleSuperuser); err != nil {
		t.Fatal(err)
	}
	secret, _, _ := store.BeginTwoFactorSetup("rescue")
	codes, err := store.ConfirmTwoFactor("rescue", mustCode(t, secret, 0))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		rec := postLogin(a, `{"username":"rescue","password":"`+twoFactorPassword+`"}`)
		pending, _ := jsonOf(t, rec)["token"].(string)
		r := postJSON(a, "/login/second-factor", `{"code":"`+codes[0]+`"}`, bearer(pending))
		if i == 0 && r.Code != http.StatusOK {
			t.Fatalf("recovery code: %d %s", r.Code, r.Body.Bytes())
		}
		if i == 1 && r.Code != http.StatusUnauthorized {
			t.Fatalf("a recovery code worked twice: %d", r.Code)
		}
	}
}

// Five wrong codes lock the account for both steps, and the right code does not get through while
// the lock stands.
func TestWrongCodesLockTheLogin(t *testing.T) {
	a, _ := newRealAdmin(t)
	store := a.store
	if err := store.CreateAdminUser("guarded", twoFactorPassword, auth.RoleSuperuser); err != nil {
		t.Fatal(err)
	}
	secret, _, _ := store.BeginTwoFactorSetup("guarded")
	if _, err := store.ConfirmTwoFactor("guarded", mustCode(t, secret, 0)); err != nil {
		t.Fatal(err)
	}
	pending := jsonOf(t, postLogin(a, `{"username":"guarded","password":"`+twoFactorPassword+`"}`))["token"].(string)
	for i := 0; i < auth.MaxLoginFailures; i++ {
		if r := postJSON(a, "/login/second-factor", `{"code":"000000"}`, bearer(pending)); r.Code != http.StatusUnauthorized {
			t.Fatalf("wrong code %d: %d", i, r.Code)
		}
	}
	if r := postJSON(a, "/login/second-factor", `{"code":"`+mustCode(t, secret, 1)+`"}`, bearer(pending)); r.Code != http.StatusTooManyRequests {
		t.Fatalf("the right code got through a lock: %d", r.Code)
	}
}

// Operators have no second factor: their login is a full session, as before.
func TestOperatorLoginHasNoSecondStep(t *testing.T) {
	a, _ := newRealAdmin(t)
	if err := a.store.CreateAdminUser("ops", twoFactorPassword, auth.RoleOperator); err != nil {
		t.Fatal(err)
	}
	rec := postLogin(a, `{"username":"ops","password":"`+twoFactorPassword+`"}`)
	body := jsonOf(t, rec)
	if _, has := body["step"]; has || rec.Code != http.StatusOK {
		t.Fatalf("operator login: %d %v", rec.Code, body)
	}
	tok, _ := body["token"].(string)
	if s := request(a, http.MethodGet, "/stats", "", bearer(tok)); s.Code != http.StatusOK {
		t.Fatalf("operator session cannot reach /stats: %d", s.Code)
	}
}

// mustCode is the code of the authenticator at a step offset from now.
func mustCode(t *testing.T, secret string, offset int) string {
	t.Helper()
	code, err := auth.TOTPCode(secret, time.Now().Add(time.Duration(offset)*30*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(code)
}

// A superuser created from the panel gets an invitation, not a password. The invited person chooses the
// password without a session, and then signs in: the login asks for the second-factor setup.
func TestInvitedSuperuserChoosesPasswordThenEnrolls(t *testing.T) {
	a, _ := newRealAdmin(t)
	if err := a.store.CreateAdminUser("root", twoFactorPassword, auth.RoleSuperuser); err != nil {
		t.Fatal(err)
	}
	root, _, err := a.store.StartSession("root")
	if err != nil {
		t.Fatal(err)
	}

	bad := postJSON(a, "/admin-users", `{"username":"guest","password":"`+twoFactorPassword+`","role":"superuser"}`, bearer(root))
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("a password given for a superuser: %d", bad.Code)
	}
	made := postJSON(a, "/admin-users", `{"username":"guest","role":"superuser"}`, bearer(root))
	if made.Code != http.StatusOK {
		t.Fatalf("invite: %d %s", made.Code, made.Body.Bytes())
	}
	token, _ := jsonOf(t, made)["inviteToken"].(string)
	if token == "" {
		t.Fatal("no invitation token")
	}

	if rec := postLogin(a, `{"username":"guest","password":"`+twoFactorPassword+`"}`); rec.Code == http.StatusOK {
		t.Fatal("the invited account signed in before it chose a password")
	}
	acc := postJSON(a, "/invite/accept", `{"token":"`+token+`","password":"`+twoFactorPassword+`"}`, nil)
	if acc.Code != http.StatusOK {
		t.Fatalf("accept: %d %s", acc.Code, acc.Body.Bytes())
	}
	if again := postJSON(a, "/invite/accept", `{"token":"`+token+`","password":"another-long-password"}`, nil); again.Code != http.StatusBadRequest {
		t.Fatalf("the invitation worked twice: %d", again.Code)
	}
	login := postLogin(a, `{"username":"guest","password":"`+twoFactorPassword+`"}`)
	if body := jsonOf(t, login); login.Code != http.StatusOK || body["step"] != "enroll" {
		t.Fatalf("first login after the invitation: %d %v", login.Code, body)
	}
}

// An operator still gets its password from the panel, as before.
func TestOperatorIsStillCreatedWithAPassword(t *testing.T) {
	a, _ := newRealAdmin(t)
	if err := a.store.CreateAdminUser("root", twoFactorPassword, auth.RoleSuperuser); err != nil {
		t.Fatal(err)
	}
	root, _, _ := a.store.StartSession("root")
	rec := postJSON(a, "/admin-users", `{"username":"ops","password":"`+twoFactorPassword+`","role":"operator"}`, bearer(root))
	if rec.Code != http.StatusOK {
		t.Fatalf("operator: %d %s", rec.Code, rec.Body.Bytes())
	}
	if _, has := jsonOf(t, rec)["inviteToken"]; has {
		t.Fatal("an operator got an invitation")
	}
}

// The setup answer carries the address as a PNG image, so an app can scan it. The image is a real PNG.
func TestEnrollmentAnswerHasAPNGQRCode(t *testing.T) {
	uri := "otpauth://totp/Lipstick:jtorres?secret=JBSWY3DPEHPK3PXP&issuer=Lipstick"
	qr := enrollQRCode(uri)
	const prefix = "data:image/png;base64,"
	if !strings.HasPrefix(qr, prefix) {
		t.Fatalf("no PNG data URL: %.40q", qr)
	}
	raw, err := base64.StdEncoding.DecodeString(qr[len(prefix):])
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(raw, []byte("\x89PNG\r\n\x1a\n")) {
		t.Fatal("the image is not a PNG")
	}
}
