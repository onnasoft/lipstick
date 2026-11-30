package admin

import (
	"encoding/base64"
	"net/http"
	"time"

	"github.com/OnnaSoft/lipstick/logger"
	"github.com/OnnaSoft/lipstick/server/auth"
	"github.com/gin-gonic/gin"
	"github.com/skip2/go-qrcode"
)

// Two-factor authentication for superusers. A login in progress answers with a step (see
// issueSession); the endpoints here complete it. Codes count against the same lock as passwords.

type codeBody struct {
	Code string `json:"code" example:"123456"`
}

type enrollStartResponse struct {
	Secret     string `json:"secret" example:"JBSWY3DPEHPK3PXP"`
	OtpauthURI string `json:"otpauthUri" example:"otpauth://totp/Lipstick:jtorres?secret=JBSWY3DPEHPK3PXP&issuer=Lipstick"`
	// QRCode is the otpauth address as a PNG image (a data: URL), for an app to scan. Empty if it could not be drawn.
	QRCode string `json:"qrCode,omitempty" example:"data:image/png;base64,iVBORw0KGgo..."`
}

// enrollQRCode draws the setup address as a PNG data URL. The secret is also returned as text, so a
// failure here only means no image.
func enrollQRCode(uri string) string {
	png, err := qrcode.Encode(uri, qrcode.Medium, 256)
	if err != nil {
		return ""
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
}

type enrollConfirmResponse struct {
	Username      string    `json:"username" example:"jtorres"`
	RecoveryCodes []string  `json:"recoveryCodes" example:"ABCDE-FGHIJ"`
	Token         string    `json:"token,omitempty"`
	ExpiresAt     time.Time `json:"expiresAt"`
}

type recoveryCodesResponse struct {
	RecoveryCodes []string `json:"recoveryCodes" example:"ABCDE-FGHIJ"`
}

// requireScope answers 403 unless the request's session has the scope a step needs.
func requireScope(c *gin.Context, scope string) bool {
	if c.GetString("adminScope") != scope {
		c.JSON(http.StatusForbidden, errorResponse{Error: "this step is not open to this session"})
		return false
	}
	return true
}

// finishLogin hands the completed session back: as a cookie for the panel, as a token otherwise.
func finishLogin(c *gin.Context, username, token string, expires time.Time) {
	if _, fromCookie := sessionFromRequest(c.Request); fromCookie {
		setSessionCookie(c, token, expires)
		c.JSON(http.StatusOK, webLoginResponse{Username: username, ExpiresAt: expires})
		return
	}
	c.JSON(http.StatusOK, loginResponse{Username: username, Token: token, ExpiresAt: expires})
}

// @Summary Finish a login with the second factor
// @Description Completes a superuser's login. The request carries the token the password step gave, as a Bearer header or the session cookie, and a code from the authenticator or one recovery code. Five wrong codes or passwords lock the account for 15 minutes. The answer is a full session.
// @Tags session
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param body body codeBody true "The code"
// @Success 200 {object} loginResponse "A full session. For the panel the token is in the session cookie instead."
// @Failure 400 {object} errorResponse "The body is not JSON with code"
// @Failure 401 {object} errorResponse "The code is not valid. Error: 'the code is not valid'"
// @Failure 403 {object} errorResponse "This token is not for a second factor"
// @Failure 429 {object} errorResponse "Too many failed logins; the Retry-After header says how long to wait"
// @Router /login/second-factor [post]
func (r *router) completeSecondFactor(c *gin.Context) {
	if !requireScope(c, auth.ScopeSecondFactor) {
		return
	}
	var body codeBody
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, errorResponse{Error: "body must be JSON with code"})
		return
	}
	name := c.GetString("adminUser")
	pending, _ := sessionFromRequest(c.Request)
	g := r.guard()
	wait, err := g.LoginBlocked(name)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, errorResponse{Error: "the login could not be checked; try again"})
		return
	}
	if wait > 0 {
		c.Header("Retry-After", wait.Round(time.Second).String())
		c.JSON(http.StatusTooManyRequests, errorResponse{Error: "too many failed logins; wait before trying again"})
		return
	}
	if err := r.admin.store.VerifyTwoFactor(name, body.Code); err != nil {
		if rerr := g.RecordLoginFailure(name); rerr != nil {
			logger.Default.Error("cannot count a failed login:", rerr)
		}
		c.JSON(http.StatusUnauthorized, errorResponse{Error: "the code is not valid"})
		return
	}
	token, expires, err := r.admin.store.StartSession(name)
	if err != nil {
		c.JSON(http.StatusInternalServerError, errorResponse{Error: "unable to create a session"})
		return
	}
	if err := r.admin.store.Logout(pending); err != nil {
		logger.Default.Error("cannot end the login step's token:", err)
	}
	if rerr := g.ClearLoginFailures(name); rerr != nil {
		logger.Default.Error("cannot clear the failed logins:", rerr)
	}
	finishLogin(c, name, token, expires)
}

// @Summary Start the authenticator setup
// @Description For a superuser whose login is at the enrollment step. Creates a secret and returns it with its otpauth address, for an authenticator app. The secret is not active until a code from the app is confirmed; calling this again replaces an unconfirmed secret.
// @Tags session
// @Security BearerAuth
// @Produce json
// @Success 200 {object} enrollStartResponse
// @Failure 401 {object} errorResponse "Missing, expired or invalid session token. Error: 'Unauthorized'"
// @Failure 403 {object} errorResponse "This step is not open to this session"
// @Failure 409 {object} errorResponse "The second factor is already active"
// @Router /account/2fa/enroll/start [post]
func (r *router) startEnrollment(c *gin.Context) {
	if !requireScope(c, auth.ScopeEnroll) {
		return
	}
	secret, uri, err := r.admin.store.BeginTwoFactorSetup(c.GetString("adminUser"))
	if err == auth.ErrTwoFactorActive {
		c.JSON(http.StatusConflict, errorResponse{Error: "the second factor is already active"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, errorResponse{Error: "unable to start the setup"})
		return
	}
	c.JSON(http.StatusOK, enrollStartResponse{Secret: secret, OtpauthURI: uri, QRCode: enrollQRCode(uri)})
}

// @Summary Confirm the authenticator setup
// @Description Activates the second factor with a code from the app, and returns the recovery codes. They are shown once. The login then completes: the answer is a full session (for the panel, the cookie is replaced).
// @Tags session
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param body body codeBody true "The code from the app"
// @Success 200 {object} enrollConfirmResponse
// @Failure 400 {object} errorResponse "The body is not JSON with code"
// @Failure 401 {object} errorResponse "The code is not valid. Error: 'the code is not valid'"
// @Failure 403 {object} errorResponse "This step is not open to this session"
// @Failure 409 {object} errorResponse "The second factor is already active, or was never started"
// @Failure 429 {object} errorResponse "Too many failed logins; the Retry-After header says how long to wait"
// @Router /account/2fa/enroll/confirm [post]
func (r *router) confirmEnrollment(c *gin.Context) {
	if !requireScope(c, auth.ScopeEnroll) {
		return
	}
	var body codeBody
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, errorResponse{Error: "body must be JSON with code"})
		return
	}
	name := c.GetString("adminUser")
	pending, _ := sessionFromRequest(c.Request)
	g := r.guard()
	if wait, err := g.LoginBlocked(name); err != nil || wait > 0 {
		if err == nil {
			c.Header("Retry-After", wait.Round(time.Second).String())
			c.JSON(http.StatusTooManyRequests, errorResponse{Error: "too many failed logins; wait before trying again"})
			return
		}
		c.JSON(http.StatusServiceUnavailable, errorResponse{Error: "the login could not be checked; try again"})
		return
	}
	codes, err := r.admin.store.ConfirmTwoFactor(name, body.Code)
	switch err {
	case nil:
	case auth.ErrTwoFactorActive, auth.ErrTwoFactorNotSetUp:
		c.JSON(http.StatusConflict, errorResponse{Error: err.Error()})
		return
	case auth.ErrInvalidCode:
		if rerr := g.RecordLoginFailure(name); rerr != nil {
			logger.Default.Error("cannot count a failed login:", rerr)
		}
		c.JSON(http.StatusUnauthorized, errorResponse{Error: "the code is not valid"})
		return
	default:
		c.JSON(http.StatusInternalServerError, errorResponse{Error: "unable to confirm the setup"})
		return
	}
	token, expires, err := r.admin.store.StartSession(name)
	if err != nil {
		c.JSON(http.StatusInternalServerError, errorResponse{Error: "unable to create a session"})
		return
	}
	if err := r.admin.store.Logout(pending); err != nil {
		logger.Default.Error("cannot end the setup token:", err)
	}
	if rerr := g.ClearLoginFailures(name); rerr != nil {
		logger.Default.Error("cannot clear the failed logins:", rerr)
	}
	if _, fromCookie := sessionFromRequest(c.Request); fromCookie {
		setSessionCookie(c, token, expires)
		c.JSON(http.StatusOK, enrollConfirmResponse{Username: name, RecoveryCodes: codes, ExpiresAt: expires})
		return
	}
	c.JSON(http.StatusOK, enrollConfirmResponse{Username: name, RecoveryCodes: codes, Token: token, ExpiresAt: expires})
}

// @Summary Replace the recovery codes
// @Description Makes ten new recovery codes and ends the old ones. Needs a current code from the authenticator, not a recovery code. The codes are shown once.
// @Tags account
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param body body codeBody true "A current code from the authenticator"
// @Success 200 {object} recoveryCodesResponse
// @Failure 400 {object} errorResponse "The body is not JSON with code"
// @Failure 401 {object} errorResponse "Missing, expired or invalid session token. Error: 'Unauthorized'"
// @Failure 403 {object} errorResponse "The X-Lipstick-CSRF header is missing, or the session is not a full one"
// @Failure 409 {object} errorResponse "The second factor is not active"
// @Failure 429 {object} errorResponse "Too many failed logins; the Retry-After header says how long to wait"
// @Router /account/2fa/recovery-codes [post]
func (r *router) regenerateRecoveryCodes(c *gin.Context) {
	if !requireScope(c, auth.ScopeFull) {
		return
	}
	var body codeBody
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, errorResponse{Error: "body must be JSON with code"})
		return
	}
	name := c.GetString("adminUser")
	g := r.guard()
	if wait, err := g.LoginBlocked(name); err != nil || wait > 0 {
		if err == nil {
			c.Header("Retry-After", wait.Round(time.Second).String())
			c.JSON(http.StatusTooManyRequests, errorResponse{Error: "too many failed logins; wait before trying again"})
			return
		}
		c.JSON(http.StatusServiceUnavailable, errorResponse{Error: "the login could not be checked; try again"})
		return
	}
	codes, err := r.admin.store.RegenerateRecoveryCodes(name, body.Code)
	switch err {
	case nil:
	case auth.ErrTwoFactorNotSetUp:
		c.JSON(http.StatusConflict, errorResponse{Error: "the second factor is not active"})
		return
	case auth.ErrInvalidCode:
		if rerr := g.RecordLoginFailure(name); rerr != nil {
			logger.Default.Error("cannot count a failed login:", rerr)
		}
		c.JSON(http.StatusUnauthorized, errorResponse{Error: "the code is not valid"})
		return
	default:
		c.JSON(http.StatusInternalServerError, errorResponse{Error: "unable to make new codes"})
		return
	}
	c.JSON(http.StatusOK, recoveryCodesResponse{RecoveryCodes: codes})
}
