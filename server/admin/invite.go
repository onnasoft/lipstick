package admin

import (
	"net/http"

	"github.com/OnnaSoft/lipstick/server/auth"
	"github.com/gin-gonic/gin"
)

// invitePage serves the page where an invitation is accepted. It holds no data, and needs no session.
func (r *router) invitePage(c *gin.Context) {
	c.Header("Content-Security-Policy", pageCSP)
	c.Header("Cache-Control", "no-store")
	c.Data(http.StatusOK, "text/html; charset=utf-8", pageFile("invite.html"))
}

type acceptInviteBody struct {
	Token    string `json:"token" example:"q8Vx2nqT1sK9wEZl0cHjR3pYb7LmUo4aGdNfXiTr5Ys"`
	Password string `json:"password" example:"a-password-of-12-or-more"`
}

// @Summary Accept an invitation
// @Description Sets the password of the superuser account the invitation was made for. The invitation works once. The account then signs in with that password, and sets up its second factor at that login. Needs no session.
// @Tags accounts
// @Accept json
// @Produce json
// @Param body body acceptInviteBody true "The invitation token and the chosen password"
// @Success 200 {object} statusResponse
// @Failure 400 {object} errorResponse "The invitation is not valid or has expired, the password is short, or the body is malformed"
// @Router /invite/accept [post]
func (r *router) acceptInvite(c *gin.Context) {
	var body acceptInviteBody
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, errorResponse{Error: "body must be JSON with token and password"})
		return
	}
	name, err := r.admin.store.AcceptInvite(body.Token, body.Password)
	if err != nil {
		if err == auth.ErrInviteInvalid {
			c.JSON(http.StatusBadRequest, errorResponse{Error: err.Error()})
			return
		}
		c.JSON(http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	setAudit(c, name, nil)
	c.JSON(http.StatusOK, statusResponse{Status: "ok"})
}
