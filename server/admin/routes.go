package admin

import (
	"bytes"
	"encoding/json"
	"strings"

	"errors"
	"fmt"
	"github.com/OnnaSoft/lipstick/helper"
	"net/http"
	"strconv"
	"time"

	"github.com/OnnaSoft/lipstick/logger"
	"github.com/OnnaSoft/lipstick/server/admin/docs"
	"github.com/OnnaSoft/lipstick/server/auth"
	"github.com/OnnaSoft/lipstick/server/config"
	"github.com/OnnaSoft/lipstick/server/db"
	"github.com/OnnaSoft/lipstick/server/manager"
	"github.com/OnnaSoft/lipstick/server/metrics"
	"github.com/gin-gonic/gin"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"
)

type router struct {
	admin *Admin
}

// maxAdminBody is the largest request body the admin API reads. Its requests are small JSON
// objects; anything larger is refused before it is read, so a request cannot fill memory.
const maxAdminBody = 64 << 10

// bodyLimit refuses a request whose declared body is larger than limit, and caps what is read
// from a body that declares no size.
func bodyLimit(limit int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.ContentLength > limit {
			c.AbortWithStatusJSON(http.StatusRequestEntityTooLarge, errorResponse{Error: "request body is too large"})
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
		c.Next()
	}
}

func configureRouter(admin *Admin) {
	router := &router{admin: admin}
	r := gin.New()
	// Every route except the public ones needs a session; see sessionGate.
	r.Use(router.addressRateGate())
	r.Use(bodyLimit(maxAdminBody))
	r.Use(router.sessionGate())

	r.GET("/health", router.health)
	r.GET("/metrics", router.metrics)
	r.GET("/ready", router.ready)
	r.GET("/admin/js/*file", serveStatic("js"))
	r.GET("/admin/css/*file", serveStatic("css"))
	r.GET("/admin/img/*file", serveStatic("img"))
	r.POST("/web/login", router.audited("session.login", nil, router.webLogin))
	r.GET("/account", router.whoAmI)
	r.POST("/account/password", router.audited("account.password_change", currentAccount, router.changeOwnPassword))
	r.POST("/account/sessions/revoke-all", router.audited("account.sessions_revoke_all", currentAccount, router.revokeOwnSessions))
	r.GET("/server", router.serverInfo)
	r.GET("/invite", router.invitePage)
	r.POST("/invite/accept", router.audited("account.invite_accept", nil, router.acceptInvite))
	r.POST("/login/second-factor", router.audited("session.second_factor", currentAccount, router.completeSecondFactor))
	r.POST("/account/2fa/enroll/start", router.audited("account.2fa_enroll_start", currentAccount, router.startEnrollment))
	r.POST("/account/2fa/enroll/confirm", router.audited("account.2fa_enroll_confirm", currentAccount, router.confirmEnrollment))
	r.POST("/account/2fa/recovery-codes", router.audited("account.2fa_recovery_regenerate", currentAccount, router.regenerateRecoveryCodes))
	r.GET("/admin-users", router.listAccounts)
	r.POST("/admin-users", router.audited("admin_account.create", nil, router.createAccount))
	r.POST("/admin-users/:username/password", router.audited("admin_account.password_reset", targetOf("username"), router.resetAccountPassword))
	r.POST("/admin-users/:username/role", router.audited("admin_account.role", targetOf("username"), router.changeAccountRole))
	r.POST("/admin-users/:username/disable", router.audited("admin_account.disable", targetOf("username"), router.disableAccount))
	r.POST("/admin-users/:username/enable", router.audited("admin_account.enable", targetOf("username"), router.enableAccount))
	r.GET("/stats", router.getStats)
	r.GET("/", router.ui)
	r.GET("/ui", func(c *gin.Context) { c.Redirect(http.StatusFound, "/") })
	r.GET("/requests", router.getRequests)
	r.GET("/audit", router.searchAudit)
	r.POST("/login", router.audited("session.login", nil, router.login))
	r.POST("/logout", router.audited("session.logout", currentAccount, router.logout))
	// The API reference and its "Authorize" button. Read-only, like the other GET routes.
	docs.SwaggerInfo.BasePath = "/"
	r.GET("/swagger/*any", ginSwagger.WrapHandler(swaggerFiles.Handler))

	r.GET("/domains", router.getDomains)
	const domainNamePath = "/domains/:domainName"

	r.GET(domainNamePath, router.getDomain)
	r.GET(domainNamePath+"/traffic", router.getTraffic)
	r.POST("/domains", router.audited("domain.create", nil, router.addDomain))
	r.POST(domainNamePath+"/disable", router.audited("domain.disable", targetOf("domainName"), router.disableDomain))
	r.POST(domainNamePath+"/enable", router.audited("domain.enable", targetOf("domainName"), router.enableDomain))
	r.PATCH(domainNamePath, router.audited("domain.update", targetOf("domainName"), router.updateDomain))
	r.DELETE(domainNamePath, router.audited("domain.delete", targetOf("domainName"), router.deleteDomain))
	r.GET(domainNamePath+"/clients", router.listClients)
	r.GET(domainNamePath+"/quota", router.getQuota)
	r.GET("/limits", router.getLimits)
	r.GET(domainNamePath+"/clients/cluster", router.listClusterClients)
	r.POST(domainNamePath+"/key/revoke", router.audited("domain.key_revoke", targetOf("domainName"), router.revokeKey))
	r.POST(domainNamePath+"/clients/:id/disconnect", router.audited("client.disconnect", targetOf2("domainName", "id"), router.disconnectClient))

	// Visitor authentication: users and API tokens of a domain.
	r.POST(domainNamePath+"/visitor-users", router.audited("visitor_user.create", targetOf("domainName"), router.addVisitorUser))
	r.GET(domainNamePath+"/visitor-users", router.listVisitorUsers)
	r.POST(domainNamePath+"/visitor-users/:username/rotate", router.audited("visitor_user.rotate", targetOf2("domainName", "username"), router.rotateVisitorUser))
	r.DELETE(domainNamePath+"/visitor-users/:username", router.audited("visitor_user.delete", targetOf2("domainName", "username"), router.deleteVisitorUser))
	r.POST(domainNamePath+"/visitor-tokens", router.audited("visitor_token.create", targetOf("domainName"), router.addVisitorToken))
	r.GET(domainNamePath+"/visitor-tokens", router.listVisitorTokens)
	r.DELETE(domainNamePath+"/visitor-tokens/:id", router.audited("visitor_token.revoke", targetOf2("domainName", "id"), router.revokeVisitorToken))

	admin.engine = r
}

// domainView is what the admin API returns for a domain. It leaves out the
// tunnel API key, which is write-only: it can be set, but never read back.
type domainView struct {
	ID                       uint     `json:"id"`
	Name                     string   `json:"name"`
	AllowMultipleConnections bool     `json:"allowMultipleConnections"`
	Passthrough              bool     `json:"passthrough"`
	AuthLatched              bool     `json:"authLatched"`
	AllowedCIDRs             []string `json:"allowedCidrs"`
	BandwidthBytesPerSecond  int64    `json:"bandwidthBytesPerSecond"`
	MonthlyQuotaBytes        int64    `json:"monthlyQuotaBytes"`
	Disabled                 bool     `json:"disabled"`
	// LastConnectedAt is when a client of the domain last connected; null before the first
	// connection. LastClientIP is the address it connected from.
	LastConnectedAt *time.Time `json:"lastConnectedAt"`
	LastClientIP    string     `json:"lastClientIp"`
	// KeyHint is the short form of the domain's key (first and last four characters), stored when
	// the key was set. Empty when there is no key, or when it was set before hints existed.
	KeyHint string `json:"keyHint" example:"a1b2…9f8e"`
}

func toDomainView(d *auth.Domain) domainView {
	return domainView{
		ID:                       d.ID,
		Name:                     d.Name,
		AllowMultipleConnections: d.AllowMultipleConnections,
		Passthrough:              d.Passthrough,
		AuthLatched:              d.AuthLatched,
		AllowedCIDRs:             splitRules(d.AllowedCIDRs),
		BandwidthBytesPerSecond:  d.BandwidthBytesPerSecond,
		MonthlyQuotaBytes:        d.MonthlyQuotaBytes,
		Disabled:                 d.Disabled,
		LastConnectedAt:          d.LastConnectedAt,
		LastClientIP:             d.LastClientIP,
		KeyHint:                  d.KeyHint,
	}
}

// writeLookupError answers a failed domain lookup: 404 when the domain does not
// exist, 500 for anything else.
func writeLookupError(c *gin.Context, err error) {
	if errors.Is(err, auth.ErrDomainNotFound) {
		c.JSON(http.StatusNotFound, errorResponse{Error: "Domain not found"})
		return
	}
	c.JSON(http.StatusInternalServerError, errorResponse{Error: "Unable to get domain"})
}

// getDomains is read-only. It needs a session like every route except health and login.
// @Summary List domains
// @Description Every domain with its policies. Client keys are never returned.
// @Tags domains
// @Security BearerAuth
// @Produce json
// @Success 200 {array} domainView
// @Failure 500 {object} errorResponse "The domains could not be read. Error: 'Unable to get domains'"
// @Router /domains [get]
func (r *router) getDomains(c *gin.Context) {

	domains, err := r.admin.authManager.GetDomains()
	if err != nil {
		c.JSON(http.StatusInternalServerError, errorResponse{Error: "Unable to get domains"})
		return
	}

	views := make([]domainView, 0, len(domains))
	for _, d := range domains {
		views = append(views, toDomainView(d))
	}
	c.JSON(http.StatusOK, views)
}

// getDomain is read-only. It needs a session like every route except health and login.
// @Summary Get one domain
// @Description One domain with its policies. The client key is never returned.
// @Tags domains
// @Security BearerAuth
// @Produce json
// @Param domainName path string true "Domain name"
// @Success 200 {object} domainView
// @Failure 404 {object} errorResponse "The domain does not exist. Error: 'Domain not found'"
// @Failure 500 {object} errorResponse "The domain could not be read. Error: 'Unable to get domain'"
// @Router /domains/{domainName} [get]
func (r *router) getDomain(c *gin.Context) {

	domainName := c.Param("domainName")
	domain, err := r.admin.authManager.GetDomain(domainName)
	if err != nil {
		writeLookupError(c, err)
		return
	}

	c.JSON(http.StatusOK, toDomainView(domain))
}

// @Summary Create a domain
// @Description Registers a domain with the key its client will use. Multiple connections are allowed unless allowMultipleConnections is false. allowedCidrs is a list of networks or addresses; empty means no restriction.
// @Tags domains
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param domain body domainCreateBody true "Domain to create"
// @Success 200 {object} statusResponse
// @Failure 400 {object} errorResponse "Invalid body. The message names the field, for example 'allowedCidrs must be a list of strings' or an invalid network or address"
// @Failure 401 {object} errorResponse "Missing, expired or invalid session token. Error: 'Unauthorized'"
// @Failure 500 {object} errorResponse "The domain could not be saved. Error: 'Unable to add domain'"
// @Failure 503 {object} errorResponse "The change was not made: the audit log is not available"
// @Router /domains [post]
func (r *router) addDomain(c *gin.Context) {
	if !r.authorized(c) {
		return
	}

	// Multiple connections are allowed unless the request says otherwise. The
	// default is set before binding, so an omitted field keeps it.
	domain := &auth.Domain{AllowMultipleConnections: true}
	raw, err := c.GetRawData()
	if err != nil {
		c.JSON(http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	if err := json.Unmarshal(raw, domain); err != nil {
		c.JSON(http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	if domain.BandwidthBytesPerSecond < 0 || domain.MonthlyQuotaBytes < 0 {
		c.JSON(http.StatusBadRequest, errorResponse{Error: "bandwidthBytesPerSecond and monthlyQuotaBytes cannot be negative (0 uses the server default)"})
		return
	}
	var rules struct {
		AllowedCIDRs []string `json:"allowedCidrs"`
	}
	if err := json.Unmarshal(raw, &rules); err != nil {
		c.JSON(http.StatusBadRequest, errorResponse{Error: "allowedCidrs must be a list of strings"})
		return
	}
	if domain.AllowedCIDRs, err = helper.NormalizeAccessRules(rules.AllowedCIDRs); err != nil {
		c.JSON(http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}

	if err := validDomainName(domain.Name); err != nil {
		c.JSON(http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	// A key is the client's password. Omitted, the server makes one and returns it once;
	// given, it must be long enough to guess only with great effort.
	generated := false
	if domain.ApiKey == "" {
		key, err := newAPIKey()
		if err != nil {
			c.JSON(http.StatusInternalServerError, errorResponse{Error: "Unable to create the key"})
			return
		}
		domain.ApiKey = key
		generated = true
	} else if len(domain.ApiKey) < minAPIKeyLength {
		c.JSON(http.StatusBadRequest, errorResponse{Error: "apiKey must be at least 32 characters, or omitted so the server generates one"})
		return
	}
	if _, err := r.admin.authManager.GetDomain(domain.Name); err == nil {
		c.JSON(http.StatusConflict, errorResponse{Error: "a domain with that name already exists"})
		return
	}

	if err := r.admin.authManager.AddDomain(domain); err != nil {
		c.JSON(http.StatusInternalServerError, errorResponse{Error: "Unable to add domain"})
		return
	}

	setAudit(c, domain.Name, map[string]any{"fields": bodyFields(raw), "generatedKey": generated})
	if generated {
		c.JSON(http.StatusOK, domainCreated{Status: "ok", ApiKey: domain.ApiKey})
		return
	}
	c.JSON(http.StatusOK, statusResponse{Status: "ok"})
}

// setDomainDisabled turns a domain off or on. Turning it off disconnects its client at
// once; the client keeps retrying and is refused until the domain is enabled again.
func (r *router) setDomainDisabled(c *gin.Context, disabled bool) {
	if !r.authorized(c) {
		return
	}
	name := c.Param("domainName")
	if err := r.admin.authManager.SetDomainDisabled(name, disabled); err != nil {
		writeLookupError(c, err)
		return
	}
	r.admin.domainChanged(name)
	c.JSON(http.StatusOK, statusResponse{Status: "ok"})
}

// @Summary Disable a domain
// @Description Turns the domain off: its client is disconnected and refused, and its visitors get 503. Settings, visitor users and traffic history are kept; enable the domain to bring it back.
// @Tags domains
// @Security BearerAuth
// @Produce json
// @Param domainName path string true "Domain name"
// @Success 200 {object} statusResponse
// @Failure 401 {object} errorResponse "Missing, expired or invalid session token. Error: 'Unauthorized'"
// @Failure 404 {object} errorResponse "The domain does not exist. Error: 'Domain not found'"
// @Failure 500 {object} errorResponse "The domain could not be changed. Error: 'Unable to update domain'"
// @Failure 503 {object} errorResponse "The change was not made: the audit log is not available"
// @Router /domains/{domainName}/disable [post]
func (r *router) disableDomain(c *gin.Context) { r.setDomainDisabled(c, true) }

// @Summary Enable a domain
// @Description Turns a disabled domain back on: its client may connect again, and its visitors are served.
// @Tags domains
// @Security BearerAuth
// @Produce json
// @Param domainName path string true "Domain name"
// @Success 200 {object} statusResponse
// @Failure 401 {object} errorResponse "Missing, expired or invalid session token. Error: 'Unauthorized'"
// @Failure 404 {object} errorResponse "The domain does not exist. Error: 'Domain not found'"
// @Failure 500 {object} errorResponse "The domain could not be changed. Error: 'Unable to update domain'"
// @Failure 503 {object} errorResponse "The change was not made: the audit log is not available"
// @Router /domains/{domainName}/enable [post]
func (r *router) enableDomain(c *gin.Context) { r.setDomainDisabled(c, false) }

// @Summary Change a domain
// @Description Changes any of: apiKey, allowMultipleConnections, passthrough (not while the domain requires visitor auth), allowedCidrs (an empty list removes the rules), authLatched (true: visitors must present a credential; needs a visitor user or token and no passthrough; false: clears the restriction). Clients of the domain are disconnected and reconnect with the new policy.
// @Tags domains
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param domainName path string true "Domain name"
// @Param changes body domainChangeBody true "Fields to change; send only those"
// @Success 200 {object} statusResponse
// @Failure 400 {object} errorResponse "Invalid body. The message names the field, for example 'allowMultipleConnections must be true or false', 'passthrough must be true or false', 'allowedCidrs must be a list of addresses or networks', or 'authLatched must be true or false'"
// @Failure 401 {object} errorResponse "Missing, expired or invalid session token. Error: 'Unauthorized'"
// @Failure 404 {object} errorResponse "The domain does not exist. Error: 'Domain not found'"
// @Failure 409 {object} errorResponse "Passthrough cannot be turned on for a domain that requires visitor authentication, or the restriction cannot be turned on with passthrough or without visitor users or tokens. Error: 'passthrough cannot be turned on: the domain requires visitor authentication'"
// @Failure 500 {object} errorResponse "The domain could not be updated. Error: 'Unable to update domain'"
// @Failure 503 {object} errorResponse "The change was not made: the audit log is not available"
// @Router /domains/{domainName} [patch]
func (r *router) updateDomain(c *gin.Context) {
	if !r.authorized(c) {
		return
	}

	domain := map[string]interface{}{}
	if err := c.BindJSON(&domain); err != nil {
		c.JSON(http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}

	domainName := c.Param("domainName")
	record, err := r.admin.authManager.GetDomain(domainName)
	if err != nil {
		writeLookupError(c, err)
		return
	}

	// Checked assertions: a wrong JSON type is a 400, not a panic.
	if raw, ok := domain["apiKey"]; ok {
		key, isString := raw.(string)
		if !isString || len(key) < minAPIKeyLength {
			c.JSON(http.StatusBadRequest, errorResponse{Error: "apiKey must be a string of at least 32 characters"})
			return
		}
		record.ApiKey = key
	}
	if raw, ok := domain["allowMultipleConnections"]; ok {
		allow, isBool := raw.(bool)
		if !isBool {
			c.JSON(http.StatusBadRequest, errorResponse{Error: "allowMultipleConnections must be true or false"})
			return
		}
		record.AllowMultipleConnections = allow
	}
	if raw, ok := domain["passthrough"]; ok {
		pass, isBool := raw.(bool)
		if !isBool {
			c.JSON(http.StatusBadRequest, errorResponse{Error: "passthrough must be true or false"})
			return
		}
		if pass && record.AuthLatched {
			c.JSON(http.StatusConflict, errorResponse{Error: "passthrough cannot be turned on: the domain requires visitor authentication"})
			return
		}
		record.Passthrough = pass
	}
	if raw, ok := domain["allowedCidrs"]; ok {
		list, isList := raw.([]interface{})
		if !isList {
			c.JSON(http.StatusBadRequest, errorResponse{Error: "allowedCidrs must be a list of addresses or networks"})
			return
		}
		items := make([]string, 0, len(list))
		for _, item := range list {
			text, isText := item.(string)
			if !isText {
				c.JSON(http.StatusBadRequest, errorResponse{Error: "allowedCidrs must be a list of strings"})
				return
			}
			items = append(items, text)
		}
		normalized, err := helper.NormalizeAccessRules(items)
		if err != nil {
			c.JSON(http.StatusBadRequest, errorResponse{Error: err.Error()})
			return
		}
		record.AllowedCIDRs = normalized
	}
	if raw, ok := domain["bandwidthBytesPerSecond"]; ok {
		n, valid := wholeNonNegative(raw)
		if !valid {
			c.JSON(http.StatusBadRequest, errorResponse{Error: "bandwidthBytesPerSecond must be a whole number, 0 or more (0 uses the server default)"})
			return
		}
		record.BandwidthBytesPerSecond = n
	}
	if raw, ok := domain["monthlyQuotaBytes"]; ok {
		n, valid := wholeNonNegative(raw)
		if !valid {
			c.JSON(http.StatusBadRequest, errorResponse{Error: "monthlyQuotaBytes must be a whole number, 0 or more (0 uses the server default)"})
			return
		}
		record.MonthlyQuotaBytes = n
	}
	if raw, ok := domain["authLatched"]; ok {
		// The restricted mode makes every visitor present a credential. The admin can set
		// it, under the same rules as a client that asks for it: not with passthrough, and
		// only when the domain has a visitor user or token to check against.
		restricted, isBool := raw.(bool)
		if !isBool {
			c.JSON(http.StatusBadRequest, errorResponse{Error: "authLatched must be true or false"})
			return
		}
		if restricted {
			if record.Passthrough {
				c.JSON(http.StatusConflict, errorResponse{Error: "authLatched cannot be turned on: the domain uses TLS passthrough"})
				return
			}
			n, err := r.admin.authManager.CountVisitorCredentials(domainName)
			if err != nil {
				c.JSON(http.StatusInternalServerError, errorResponse{Error: "Unable to update domain"})
				return
			}
			if n == 0 {
				c.JSON(http.StatusConflict, errorResponse{Error: "authLatched cannot be turned on: the domain has no visitor users or tokens; create one first"})
				return
			}
			logger.Default.Info(fmt.Sprintf("restricted mode set by admin for domain %s", record.Name))
		} else {
			logger.Default.Info(fmt.Sprintf("restricted mode cleared by admin for domain %s", record.Name))
		}
		record.AuthLatched = restricted
	}

	if err := r.admin.authManager.UpdateDomain(record); err != nil {
		c.JSON(http.StatusInternalServerError, errorResponse{Error: "Unable to update domain"})
		return
	}
	// A new key or a new policy must apply to the clients already connected.
	r.admin.domainChanged(record.Name)

	setAudit(c, domainName, map[string]any{"fields": mapKeys(domain)})
	c.JSON(http.StatusOK, statusResponse{Status: "ok"})
}

// @Summary Delete a domain
// @Description Removes the domain and disconnects its clients.
// @Tags domains
// @Security BearerAuth
// @Produce json
// @Param domainName path string true "Domain name"
// @Success 200 {object} statusResponse
// @Failure 401 {object} errorResponse "Missing, expired or invalid session token. Error: 'Unauthorized'"
// @Failure 404 {object} errorResponse "The domain does not exist. Error: 'Domain not found'"
// @Failure 500 {object} errorResponse "The domain could not be deleted. Error: 'Unable to delete domain'"
// @Failure 503 {object} errorResponse "The change was not made: the audit log is not available"
// @Router /domains/{domainName} [delete]
func (r *router) deleteDomain(c *gin.Context) {
	if !r.authorized(c) {
		return
	}

	domainName := c.Param("domainName")
	record, err := r.admin.authManager.GetDomain(domainName)
	if err != nil {
		writeLookupError(c, err)
		return
	}

	if err := r.admin.authManager.DelDomain(record.ID); err != nil {
		c.JSON(http.StatusInternalServerError, errorResponse{Error: "Unable to delete domain"})
		return
	}
	r.admin.domainChanged(record.Name)

	c.JSON(http.StatusOK, statusResponse{Status: "ok"})
}

// @Summary Health check
// @Description Checks the database and, in a cluster, NATS. 200 when every check passes; 503 when one fails, naming the failed check without the error text. Needs no session.
// @Tags system
// @Produce json
// @Success 200 {object} healthResponse
// @Failure 503 {object} healthResponse "At least one check failed: its value is down"
// @Router /health [get]
func (r *router) health(c *gin.Context) {
	checks := make(map[string]string, len(r.admin.health))
	ok := true
	for _, h := range r.admin.health {
		if err := runCheck(h.check); err != nil {
			checks[h.name] = "down"
			ok = false
			logger.Default.Error("health: ", h.name, " is down:", err)
			continue
		}
		checks[h.name] = "ok"
	}
	// The answer names the dependency but not the error: the port is public to the
	// machine's network, and error texts can reveal addresses or credentials.
	if !ok {
		c.JSON(http.StatusServiceUnavailable, healthResponse{Status: "degraded", Checks: checks})
		return
	}
	c.JSON(http.StatusOK, healthResponse{Status: "ok", Checks: checks})
}

// unreadyReasons returns why the server should not take new traffic: its own conditions
// that are not met, then each dependency that is down. Only names are returned, never
// error texts, for the same reason as /health.
func (r *router) unreadyReasons(report bool) []string {
	var reasons []string
	if r.admin.readiness != nil {
		reasons = append(reasons, r.admin.readiness()...)
	}
	for _, h := range r.admin.health {
		if err := runCheck(h.check); err != nil {
			if report {
				logger.Default.Error("readiness: ", h.name, " is down:", err)
			}
			reasons = append(reasons, h.name)
		}
	}
	return reasons
}

// readinessFamilies exports readiness for /metrics: lipstick_ready is 1 when the server
// can take traffic, and lipstick_dependency_up is 1 or 0 for each dependency.
func (r *router) readinessFamilies() []metrics.Family {
	down := map[string]bool{}
	for _, reason := range r.unreadyReasons(false) {
		down[reason] = true
	}
	ready := 1.0
	if len(down) > 0 {
		ready = 0
	}
	var deps []metrics.Sample
	for _, h := range r.admin.health {
		up := 1.0
		if down[h.name] {
			up = 0
		}
		deps = append(deps, metrics.Sample{Labels: map[string]string{"check": h.name}, Value: up})
	}
	return []metrics.Family{
		{Name: "lipstick_ready", Help: "1 when the server can take new traffic, 0 when it is draining or a dependency is down.", Type: metrics.Gauge, Samples: []metrics.Sample{{Value: ready}}},
		{Name: "lipstick_dependency_up", Help: "1 when a dependency answers its check, 0 when it does not.", Type: metrics.Gauge, Samples: deps},
	}
}

// @Summary Readiness
// @Description Whether this server should take new traffic. 200 when it is listening, not shutting down, and every dependency answers. 503 lists the conditions that are not met, by name. Public, like /health; a load balancer should use this one, /health reports state for people.
// @Tags health
// @Produce json
// @Success 200 {object} readyResponse
// @Failure 503 {object} readyResponse "Not ready: the reasons name what is not met"
// @Router /ready [get]
func (r *router) ready(c *gin.Context) {
	reasons := r.unreadyReasons(true)
	if len(reasons) > 0 {
		c.JSON(http.StatusServiceUnavailable, readyResponse{Status: "not ready", Reasons: reasons})
		return
	}
	c.JSON(http.StatusOK, readyResponse{Status: "ready", Reasons: []string{}})
}

// runCheck runs one check with a deadline, so a hung dependency cannot hang /health.
func runCheck(fn func() error) error {
	done := make(chan error, 1)
	go func() { done <- fn() }()
	select {
	case err := <-done:
		return err
	case <-time.After(2 * time.Second):
		return errors.New("no answer within 2 seconds")
	}
}

// getTraffic returns the daily usage of one domain between two dates, both in
// YYYY-MM-DD format. It is in the admin API because it reveals per-domain usage.
// getTraffic is read-only. It needs a session like every route except health and login.
// @Summary Daily traffic of a domain
// @Description Bytes transferred per day between two dates, inclusive.
// @Tags domains
// @Security BearerAuth
// @Produce json
// @Param domainName path string true "Domain name"
// @Param from query string true "First day, YYYY-MM-DD"
// @Param to query string true "Last day, YYYY-MM-DD"
// @Success 200 {object} trafficResponse
// @Failure 400 {object} errorResponse "Invalid date. Error: 'Invalid 'from' parameter, use YYYY-MM-DD' or 'Invalid 'to' parameter, use YYYY-MM-DD'"
// @Failure 500 {object} errorResponse "The traffic could not be read. Error: 'Unable to get config', 'Unable to connect to database' or 'Unable to read traffic'"
// @Router /domains/{domainName}/traffic [get]
func (r *router) getTraffic(c *gin.Context) {
	domainName := c.Param("domainName")
	fromParam := c.Query("from")
	toParam := c.Query("to")

	from, err := time.Parse("2006-01-02", fromParam)
	if err != nil {
		c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid 'from' parameter, use YYYY-MM-DD"})
		return
	}
	to, err := time.Parse("2006-01-02", toParam)
	if err != nil {
		c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid 'to' parameter, use YYYY-MM-DD"})
		return
	}
	to = to.Add(23*time.Hour + 59*time.Minute + 59*time.Second)

	conf, err := config.GetConfig()
	if err != nil {
		logger.Default.Error("Error getting configuration:", err)
		c.JSON(http.StatusInternalServerError, errorResponse{Error: "Unable to get config"})
		return
	}

	connection, err := db.GetConnection(conf.Database)
	if err != nil {
		logger.Default.Error("Error connecting to database:", err)
		c.JSON(http.StatusInternalServerError, errorResponse{Error: "Unable to connect to database"})
		return
	}

	var consumptions []db.DailyConsumption
	if err := connection.Where("domain = ? AND date >= ? AND date <= ?", domainName, from, to).Find(&consumptions).Error; err != nil {
		logger.Default.Error("Error reading traffic for domain:", domainName, "Error:", err)
		c.JSON(http.StatusInternalServerError, errorResponse{Error: "Unable to read traffic"})
		return
	}

	c.JSON(http.StatusOK, trafficResponse{
		Domain:       domainName,
		From:         fromParam,
		To:           toParam,
		Consumptions: toDailyConsumptions(consumptions),
	})
}

// getStats returns the live state of every domain: clients, sessions, pending
// visitors, bytes since start, and intranet ports.
// getStats is read-only. It needs a session like every route except health and login.
// @Summary Live state of every domain
// @Description Clients, active sessions, pending visitors, bytes since start, and intranet ports for each domain, added up over every server of the cluster that reported in the last 20 seconds. Read from the database, so any server answers the same.
// @Tags domains
// @Security BearerAuth
// @Produce json
// @Success 200 {array} manager.DomainStats
// @Failure 503 {object} errorResponse "The database that holds the cluster state does not answer"
// @Router /stats [get]
func (r *router) getStats(c *gin.Context) {
	if r.admin.stats == nil {
		c.JSON(http.StatusOK, []manager.DomainStats{})
		return
	}
	stats, err := r.admin.stats()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, errorResponse{Error: "the state of the cluster is not available right now"})
		return
	}
	c.JSON(http.StatusOK, stats)
}

// ui serves the panel. The page holds no data: it reads the public read-only
// endpoints, so nothing sensitive is in the HTML itself.
// @Summary Admin panel
// @Description HTML panel that reads /stats, /requests and the daily traffic.
// @Tags system
// @Produce html
// @Success 200 {string} string "HTML page"
// @Router / [get]
func (r *router) ui(c *gin.Context) {
	c.Header("Content-Security-Policy", pageCSP)
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("X-Frame-Options", "DENY")
	c.Header("Referrer-Policy", "no-referrer")
	c.Header("Cache-Control", "no-store")
	c.Data(http.StatusOK, "text/html; charset=utf-8", pageFile("index.html"))
}

// getRequests returns finished requests, newest first. Filters: domain, port
// (the proxy or an intranet port), and a
// time range with from and to (RFC 3339 or YYYY-MM-DD; a date in "to" includes
// that whole day). Without a time range the newest requests come from memory.
// limit defaults to 100 and is capped at 500.
// getRequests is read-only. It needs a session like every route except health and login.
// @Summary Recent HTTP requests
// @Description Finished HTTP requests, newest first, read from the database (about two seconds of delay): domain, port the visitor came in on, method, path without query, status, duration and response size. Headers and bodies are never stored. Without from or to, the newest requests come from memory; with a time range they come from the database (kept 7 days).
// @Tags requests
// @Security BearerAuth
// @Produce json
// @Param domain query string false "Only this domain"
// @Param port query int false "Only this port: 5050 is the proxy, others are intranet ports"
// @Param limit query int false "How many, 1 to 500" default(100)
// @Param from query string false "Start of the range: RFC 3339 or YYYY-MM-DD"
// @Param to query string false "End of the range: RFC 3339 or YYYY-MM-DD (a date includes the whole day)"
// @Success 200 {array} manager.RequestRecord
// @Failure 400 {object} errorResponse "Invalid parameter. Error: 'port must be between 1 and 65535', 'limit must be a positive number', 'from must be RFC 3339 or YYYY-MM-DD', 'to must be RFC 3339 or YYYY-MM-DD', or a range error"
// @Failure 503 {object} errorResponse "The request history is not available: the database does not answer"
// @Router /requests [get]
func (r *router) getRequests(c *gin.Context) {
	q := manager.RequestQuery{Domain: c.Query("domain"), Limit: 100}
	if raw := c.Query("port"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 65535 {
			c.JSON(http.StatusBadRequest, errorResponse{Error: "port must be between 1 and 65535"})
			return
		}
		q.Port = n
	}
	if raw := c.Query("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			c.JSON(http.StatusBadRequest, errorResponse{Error: "limit must be a positive number"})
			return
		}
		q.Limit = min(n, 500)
	}
	from, err := parseTimeParam(c.Query("from"), false)
	if err != nil {
		c.JSON(http.StatusBadRequest, errorResponse{Error: "from must be RFC 3339 or YYYY-MM-DD"})
		return
	}
	to, err := parseTimeParam(c.Query("to"), true)
	if err != nil {
		c.JSON(http.StatusBadRequest, errorResponse{Error: "to must be RFC 3339 or YYYY-MM-DD"})
		return
	}
	q.From, q.To = from, to

	if r.admin.requests == nil {
		c.JSON(http.StatusOK, []manager.RequestRecord{})
		return
	}
	list, err := r.admin.requests(q)
	if errors.Is(err, manager.ErrHistoryUnavailable) || err != nil {
		c.JSON(http.StatusServiceUnavailable, errorResponse{Error: "the request log is not available right now"})
		return
	}
	c.JSON(http.StatusOK, list)
}

// parseTimeParam accepts RFC 3339 or a calendar date. A date in an end position
// (asEnd) becomes the start of the following day, so the whole day is included.
// An empty value is the zero time.
func parseTimeParam(raw string, asEnd bool) (time.Time, error) {
	if raw == "" {
		return time.Time{}, nil
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t, nil
	}
	t, err := time.Parse("2006-01-02", raw)
	if err != nil {
		return time.Time{}, err
	}
	if asEnd {
		t = t.AddDate(0, 0, 1)
	}
	return t, nil
}

// domainNameParam returns the domain named in the path, after checking the session token.
func (r *router) visitorDomain(c *gin.Context) (string, bool) {
	if !r.authorized(c) {
		return "", false
	}
	name := c.Param("domainName")
	if _, err := r.admin.authManager.GetDomain(name); err != nil {
		writeLookupError(c, err)
		return "", false
	}
	return name, true
}

type visitorUserBody struct {
	Username string `json:"username"`
	// Secret is optional. If it is omitted, the server generates one and returns it once.
	Secret string `json:"secret,omitempty"`
}

// @Summary Add a visitor user
// @Description Creates a user of a restricted domain with its own secret. Send the secret in the body (at least 32 characters) or omit it: then the server generates one and returns it in this response, the only time it is shown. The user signs each request with HMAC-SHA256 using that secret and sends it in the Authorization header as LipstickHMAC user, ts, nonce and sig. Usernames: 1 to 64 letters, digits, dots, underscores, at signs or hyphens.
// @Description Example: after logging in (see /login), curl -k -X POST 'https://127.0.0.1:5051/domains/localhost/visitor-users' -H 'Content-Type: application/json' -H 'Authorization: Bearer <token>' -d '{"username": "jtorres"}'. Without a valid token the answer is 401.
// @Tags visitor-auth
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param domainName path string true "Domain name"
// @Param user body visitorUserBody true "Username and optional secret"
// @Success 200 {object} visitorUserResponse
// @Failure 400 {object} errorResponse "Invalid body, or the user could not be created. Errors: 'username must be 1 to 64 letters, digits, dots, underscores, at signs or hyphens', 'secret must be at least 32 characters', 'a visitor user with that name already exists', or malformed JSON"
// @Failure 401 {object} errorResponse "Missing, expired or invalid session token. Error: 'Unauthorized'"
// @Failure 404 {object} errorResponse "The domain does not exist. Error: 'Domain not found'"
// @Failure 500 {object} errorResponse "The domain could not be read. Error: 'Unable to get domain'"
// @Failure 503 {object} errorResponse "The change was not made: the audit log is not available"
// @Router /domains/{domainName}/visitor-users [post]
func (r *router) addVisitorUser(c *gin.Context) {
	name, ok := r.visitorDomain(c)
	if !ok {
		return
	}
	var body visitorUserBody
	if err := c.BindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	secret, err := r.admin.authManager.AddVisitorUser(name, body.Username, body.Secret)
	if err != nil {
		c.JSON(http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	setAudit(c, name+"/"+body.Username, map[string]any{"secretGenerated": body.Secret == ""})
	out := visitorUserResponse{Status: "ok", Username: body.Username}
	if body.Secret == "" {
		// Generated here, so it is shown once, in this response only.
		out.Secret = secret
	}
	c.JSON(http.StatusOK, out)
}

// rotateVisitorUser replaces a user's secret. The old one stops working at once.
// @Summary Rotate a visitor user's secret
// @Description Replaces the secret of a user and returns the new one, shown once. The old secret stops working at once.
// @Tags visitor-auth
// @Security BearerAuth
// @Produce json
// @Param domainName path string true "Domain name"
// @Param username path string true "Username"
// @Success 200 {object} visitorUserResponse
// @Failure 401 {object} errorResponse "Missing, expired or invalid session token. Error: 'Unauthorized'"
// @Failure 404 {object} errorResponse "The domain or the user does not exist. Errors: 'Domain not found' or 'visitor user not found'"
// @Failure 500 {object} errorResponse "The secret could not be rotated. Error: 'unable to rotate secret'"
// @Failure 503 {object} errorResponse "The change was not made: the audit log is not available"
// @Router /domains/{domainName}/visitor-users/{username}/rotate [post]
func (r *router) rotateVisitorUser(c *gin.Context) {
	name, ok := r.visitorDomain(c)
	if !ok {
		return
	}
	username := c.Param("username")
	secret, err := r.admin.authManager.RotateVisitorUser(name, username)
	if errors.Is(err, auth.ErrUserNotFound) {
		c.JSON(http.StatusNotFound, errorResponse{Error: err.Error()})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, errorResponse{Error: "unable to rotate secret"})
		return
	}
	c.JSON(http.StatusOK, visitorUserResponse{Status: "ok", Username: username, Secret: secret})
}

// @Summary List visitor users
// @Description Usernames of a domain. Secrets are never returned.
// @Tags visitor-auth
// @Security BearerAuth
// @Produce json
// @Param domainName path string true "Domain name"
// @Success 200 {array} string
// @Failure 401 {object} errorResponse "Missing, expired or invalid session token. Error: 'Unauthorized'"
// @Failure 404 {object} errorResponse "The domain does not exist. Error: 'Domain not found'"
// @Failure 500 {object} errorResponse "The users could not be listed. Error: 'unable to list users'"
// @Router /domains/{domainName}/visitor-users [get]
func (r *router) listVisitorUsers(c *gin.Context) {
	name, ok := r.visitorDomain(c)
	if !ok {
		return
	}
	users, err := r.admin.authManager.ListVisitorUsers(name)
	if err != nil {
		c.JSON(http.StatusInternalServerError, errorResponse{Error: "unable to list users"})
		return
	}
	c.JSON(http.StatusOK, users)
}

// @Summary Delete a visitor user
// @Description Removes the user; their access ends at once.
// @Tags visitor-auth
// @Security BearerAuth
// @Produce json
// @Param domainName path string true "Domain name"
// @Param username path string true "Username"
// @Success 200 {object} statusResponse
// @Failure 401 {object} errorResponse "Missing, expired or invalid session token. Error: 'Unauthorized'"
// @Failure 404 {object} errorResponse "The domain or the user does not exist. Errors: 'Domain not found' or 'visitor user not found'"
// @Failure 500 {object} errorResponse "The domain could not be read. Error: 'Unable to get domain'"
// @Failure 503 {object} errorResponse "The change was not made: the audit log is not available"
// @Router /domains/{domainName}/visitor-users/{username} [delete]
func (r *router) deleteVisitorUser(c *gin.Context) {
	name, ok := r.visitorDomain(c)
	if !ok {
		return
	}
	if err := r.admin.authManager.DeleteVisitorUser(name, c.Param("username")); err != nil {
		c.JSON(http.StatusNotFound, errorResponse{Error: err.Error()})
		return
	}
	c.JSON(http.StatusOK, statusResponse{Status: "ok"})
}

type visitorTokenBody struct {
	Name         string   `json:"name"`
	Methods      []string `json:"methods"`
	PathPrefixes []string `json:"pathPrefixes"`
}

// addVisitorToken returns the token once. It is not stored and cannot be read again.
// @Summary Create an API token
// @Description Creates a Bearer token with permissions: methods (or "*") and path prefixes. The token value is returned once; only its SHA-256 hash is stored. The response has no id: list the tokens to get it.
// @Tags visitor-auth
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param domainName path string true "Domain name"
// @Param token body visitorTokenBody true "Name, methods and path prefixes"
// @Success 200 {object} visitorTokenCreated
// @Failure 400 {object} errorResponse "Invalid body, or the token could not be created. Errors: 'token name must be 1 to 64 characters', 'a token needs at least one method, or *', or malformed JSON"
// @Failure 401 {object} errorResponse "Missing, expired or invalid session token. Error: 'Unauthorized'"
// @Failure 404 {object} errorResponse "The domain does not exist. Error: 'Domain not found'"
// @Failure 500 {object} errorResponse "The domain could not be read. Error: 'Unable to get domain'"
// @Failure 503 {object} errorResponse "The change was not made: the audit log is not available"
// @Router /domains/{domainName}/visitor-tokens [post]
func (r *router) addVisitorToken(c *gin.Context) {
	name, ok := r.visitorDomain(c)
	if !ok {
		return
	}
	var body visitorTokenBody
	if err := c.BindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	token, err := r.admin.authManager.AddVisitorToken(name, body.Name, body.Methods, body.PathPrefixes)
	if err != nil {
		c.JSON(http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	setAudit(c, name+"/"+body.Name, map[string]any{"methods": body.Methods, "pathPrefixes": body.PathPrefixes})
	c.JSON(http.StatusOK, visitorTokenCreated{Name: body.Name, Token: token, Note: "shown once; store it now"})
}

// @Summary List API tokens
// @Description Tokens of a domain without their values: id, name, methods, path prefixes, creation time, and whether they are revoked.
// @Tags visitor-auth
// @Security BearerAuth
// @Produce json
// @Param domainName path string true "Domain name"
// @Success 200 {array} visitorTokenItem
// @Failure 401 {object} errorResponse "Missing, expired or invalid session token. Error: 'Unauthorized'"
// @Failure 404 {object} errorResponse "The domain does not exist. Error: 'Domain not found'"
// @Failure 500 {object} errorResponse "The tokens could not be listed. Error: 'unable to list tokens'"
// @Router /domains/{domainName}/visitor-tokens [get]
func (r *router) listVisitorTokens(c *gin.Context) {
	name, ok := r.visitorDomain(c)
	if !ok {
		return
	}
	recs, err := r.admin.authManager.ListVisitorTokens(name)
	if err != nil {
		c.JSON(http.StatusInternalServerError, errorResponse{Error: "unable to list tokens"})
		return
	}
	out := make([]visitorTokenItem, 0, len(recs))
	for _, t := range recs {
		out = append(out, visitorTokenItem{
			ID: t.ID, Name: t.Name, Methods: t.Methods, PathPrefixes: t.PathPrefixes,
			CreatedAt: t.CreatedAt, Revoked: t.RevokedAt != nil,
		})
	}
	c.JSON(http.StatusOK, out)
}

// @Summary Revoke an API token
// @Description The token stops working at once.
// @Tags visitor-auth
// @Security BearerAuth
// @Produce json
// @Param domainName path string true "Domain name"
// @Param id path int true "Token id"
// @Success 200 {object} statusResponse
// @Failure 400 {object} errorResponse "The id is not a number. Error: 'id must be a number'"
// @Failure 401 {object} errorResponse "Missing, expired or invalid session token. Error: 'Unauthorized'"
// @Failure 404 {object} errorResponse "The domain or the token does not exist. Errors: 'Domain not found' or 'visitor token not found'"
// @Failure 500 {object} errorResponse "The domain could not be read. Error: 'Unable to get domain'"
// @Failure 503 {object} errorResponse "The change was not made: the audit log is not available"
// @Router /domains/{domainName}/visitor-tokens/{id} [delete]
func (r *router) revokeVisitorToken(c *gin.Context) {
	name, ok := r.visitorDomain(c)
	if !ok {
		return
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, errorResponse{Error: "id must be a number"})
		return
	}
	if err := r.admin.authManager.RevokeVisitorToken(name, uint(id)); err != nil {
		c.JSON(http.StatusNotFound, errorResponse{Error: err.Error()})
		return
	}
	c.JSON(http.StatusOK, statusResponse{Status: "ok"})
}

// splitRules turns the stored comma-separated rules into the list the API shows.
func splitRules(stored string) []string {
	if stored == "" {
		return []string{}
	}
	return strings.Split(stored, ",")
}

// toDailyConsumptions converts the database rows to the documented response type.
func toDailyConsumptions(rows []db.DailyConsumption) []dailyConsumption {
	out := make([]dailyConsumption, 0, len(rows))
	for _, r := range rows {
		out = append(out, dailyConsumption{ID: r.ID, Domain: r.Domain, Date: r.Date, Month: r.Month,
			BytesUsed: r.BytesUsed, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt})
	}
	return out
}

// wholeNonNegative reads a JSON number that is a whole number, 0 or more.
func wholeNonNegative(raw any) (int64, bool) {
	f, ok := raw.(float64)
	if !ok || f < 0 || f != float64(int64(f)) {
		return 0, false
	}
	return int64(f), true
}

// @Summary Prometheus metrics
// @Description The server's numbers in the Prometheus text format: connected clients, sessions, pending visitors, traffic per domain, responses by status class, refusals by reason, backend timeouts, tunnels opened, and process resources. Public, so a scraper needs no session; the listener should stay on a private address.
// @Tags health
// @Produce plain
// @Success 200 {string} string "Prometheus text exposition"
// @Failure 503 {object} errorResponse "Metrics are not configured on this server"
// @Router /metrics [get]
func (r *router) metrics(c *gin.Context) {
	if r.admin.metrics == nil {
		c.JSON(http.StatusServiceUnavailable, errorResponse{Error: "metrics are not configured on this server"})
		return
	}
	families := append(r.admin.metrics(), r.readinessFamilies()...)
	var b bytes.Buffer
	if err := metrics.Render(&b, families); err != nil {
		c.JSON(http.StatusInternalServerError, errorResponse{Error: "metrics could not be written"})
		return
	}
	c.Data(http.StatusOK, "text/plain; version=0.0.4; charset=utf-8", b.Bytes())
}
