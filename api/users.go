package api

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	ldapclient "github.com/halladj/ldap-admin-tool/internal/ldap"
	"github.com/halladj/ldap-admin-tool/internal/mail"
	"github.com/halladj/ldap-admin-tool/internal/password"
	"github.com/halladj/ldap-admin-tool/internal/pdf"
	"github.com/halladj/ldap-admin-tool/internal/types"
	"github.com/halladj/ldap-admin-tool/internal/validate"
)

// listUsers godoc
//
//	@Summary	List all users
//	@Tags		users
//	@Produce	json
//	@Security	ApiKeyAuth
//	@Success	200	{array}		types.UserDetails
//	@Failure	500	{object}	ErrorResponse
//	@Router		/users [get]
func (s *Server) listUsers(c *gin.Context) {
	client, err := s.newClient()
	if err != nil {
		s.fail(c, err)
		return
	}
	defer client.Close()

	users, err := client.ListUsers()
	if err != nil {
		s.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, users)
}

// getUser godoc
//
//	@Summary	Get a user by UID
//	@Tags		users
//	@Produce	json
//	@Security	ApiKeyAuth
//	@Param		uid	path		string	true	"Username"
//	@Success	200	{object}	types.UserDetails
//	@Failure	404	{object}	ErrorResponse
//	@Failure	500	{object}	ErrorResponse
//	@Router		/users/{uid} [get]
func (s *Server) getUser(c *gin.Context) {
	uid := c.Param("uid")
	client, err := s.newClient()
	if err != nil {
		s.fail(c, err)
		return
	}
	defer client.Close()

	user, err := client.QueryUser(uid)
	if err != nil {
		s.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, user)
}

// createUser godoc
//
//	@Summary	Create a new user
//	@Tags		users
//	@Accept		json
//	@Produce	json
//	@Security	ApiKeyAuth
//	@Param		body	body		CreateUserRequest	true	"User creation request"
//	@Success	201		{object}	CreateUserResponse
//	@Failure	400		{object}	ErrorResponse
//	@Failure	500		{object}	ErrorResponse
//	@Router		/users [post]
func (s *Server) createUser(c *gin.Context) {
	var req CreateUserRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		s.badRequest(c, err)
		return
	}

	req.FirstName = strings.TrimSpace(req.FirstName)
	req.LastName = strings.TrimSpace(req.LastName)
	req.Email = strings.TrimSpace(req.Email)
	if req.UID == "" {
		req.UID = validate.DefaultUID(req.FirstName, req.LastName)
	}
	if err := firstErr(
		validate.PersonName("first_name", req.FirstName),
		validate.PersonName("last_name", req.LastName),
		validate.Email(req.Email),
		validate.UID(req.UID),
		validateGroups(req.Groups),
	); err != nil {
		s.badRequest(c, err)
		return
	}
	generated := req.Password == ""
	if generated {
		var err error
		req.Password, err = password.Generate(16)
		if err != nil {
			s.fail(c, fmt.Errorf("failed to generate password: %w", err))
			return
		}
	} else if err := validate.Password(req.Password); err != nil {
		s.badRequest(c, err)
		return
	}
	if req.GID == 0 {
		req.GID = s.cfg.DefaultGID
	}

	client, err := s.newClient()
	if err != nil {
		s.fail(c, err)
		return
	}
	defer client.Close()

	uidNumber, err := client.GetNextUIDNumber()
	if err != nil {
		s.fail(c, err)
		return
	}

	user := types.User{
		FirstName: req.FirstName,
		LastName:  req.LastName,
		UID:       req.UID,
		Email:     req.Email,
		Password:  req.Password,
		GID:       req.GID,
	}

	if _, err := client.CreateUser(user, uidNumber); err != nil {
		s.fail(c, err)
		return
	}

	resp := CreateUserResponse{
		UID:       req.UID,
		UIDNumber: uidNumber,
	}
	if generated {
		// Return the generated password so the admin can hand it over if no email is sent.
		resp.Password = req.Password
	}

	for _, g := range req.Groups {
		if err := client.AddToGroup(req.UID, g); err != nil {
			s.log.Warn("failed to add new user to group", "uid", req.UID, "group", g, "err", err,
				"request_id", c.GetString("request_id"))
			resp.GroupErrors = append(resp.GroupErrors, fmt.Sprintf("%s: %s", g, publicMessage(err)))
			continue
		}
		resp.Groups = append(resp.Groups, g)
	}
	user.Groups = resp.Groups

	if req.SendPDF || req.SendEmail {
		pdfBytes, err := pdf.Generate(s.cfg, user)
		if err != nil {
			s.log.Error("failed to generate credentials PDF", "uid", req.UID, "err", err)
		} else if req.SendEmail {
			if err := mail.SendWelcome(mail.WelcomeEmail{
				From:      s.cfg.SenderEmail,
				To:        req.Email,
				FirstName: req.FirstName,
				LastName:  req.LastName,
				UID:       req.UID,
				PDF:       pdfBytes,
				Support:   s.cfg.SupportEmail,
			}); err != nil {
				s.log.Error("failed to send welcome email", "uid", req.UID, "err", err)
			} else {
				resp.EmailSent = true
			}
		}
	}

	s.log.Info("user created", "uid", req.UID, "uid_number", uidNumber, "request_id", c.GetString("request_id"))
	c.JSON(http.StatusCreated, resp)
}

// deleteUser godoc
//
//	@Summary	Delete a user
//	@Tags		users
//	@Produce	json
//	@Security	ApiKeyAuth
//	@Param		uid	path	string	true	"Username"
//	@Success	204
//	@Failure	404	{object}	ErrorResponse
//	@Failure	500	{object}	ErrorResponse
//	@Router		/users/{uid} [delete]
func (s *Server) deleteUser(c *gin.Context) {
	uid := c.Param("uid")
	client, err := s.newClient()
	if err != nil {
		s.fail(c, err)
		return
	}
	defer client.Close()

	if err := client.DeleteUser(uid); err != nil {
		s.fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// changePassword godoc
//
//	@Summary	Change a user's password
//	@Tags		users
//	@Accept		json
//	@Produce	json
//	@Security	ApiKeyAuth
//	@Param		uid		path		string					true	"Username"
//	@Param		body	body		ChangePasswordRequest	false	"Leave password empty to auto-generate"
//	@Success	200		{object}	ChangePasswordResponse
//	@Failure	400		{object}	ErrorResponse
//	@Failure	500		{object}	ErrorResponse
//	@Router		/users/{uid}/password [put]
func (s *Server) changePassword(c *gin.Context) {
	uid := c.Param("uid")
	var req ChangePasswordRequest
	// The body is optional (empty body = auto-generate), but a malformed one is an error.
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		s.badRequest(c, err)
		return
	}

	newPass := req.Password
	if newPass == "" {
		var err error
		newPass, err = password.Generate(16)
		if err != nil {
			s.fail(c, err)
			return
		}
	} else if err := validate.Password(newPass); err != nil {
		s.badRequest(c, err)
		return
	}

	client, err := s.newClient()
	if err != nil {
		s.fail(c, err)
		return
	}
	defer client.Close()

	if err := client.ChangePassword(uid, newPass); err != nil {
		s.fail(c, err)
		return
	}

	resp := ChangePasswordResponse{}
	if req.Password == "" {
		resp.Password = newPass
	}
	if req.SendEmail {
		if err := s.sendPasswordResetEmail(client, uid, newPass); err != nil {
			s.log.Error("failed to send password reset email", "uid", uid, "err", err,
				"request_id", c.GetString("request_id"))
			resp.EmailError = "the password was changed, but the email could not be sent"
			if errors.Is(err, errNoEmail) {
				resp.EmailError = "the password was changed, but the user has no email address in LDAP"
			}
		} else {
			resp.EmailSent = true
		}
	}
	s.log.Info("password changed", "uid", uid, "email_sent", resp.EmailSent, "request_id", c.GetString("request_id"))
	c.JSON(http.StatusOK, resp)
}

var errNoEmail = errors.New("user has no email address")

// sendPasswordResetEmail emails the new credentials PDF to the address stored in LDAP.
func (s *Server) sendPasswordResetEmail(client *ldapclient.Client, uid, newPass string) error {
	details, err := client.QueryUser(uid)
	if err != nil {
		return err
	}
	if details.Email == "" {
		return errNoEmail
	}
	user := types.User{
		FirstName: details.FirstName,
		LastName:  details.LastName,
		UID:       details.UID,
		Email:     details.Email,
		Password:  newPass,
		Groups:    details.Groups,
	}
	pdfBytes, err := pdf.Generate(s.cfg, user)
	if err != nil {
		return fmt.Errorf("generate PDF: %w", err)
	}
	return mail.SendWelcome(mail.WelcomeEmail{
		From:          s.cfg.SenderEmail,
		To:            details.Email,
		FirstName:     details.FirstName,
		LastName:      details.LastName,
		UID:           details.UID,
		PDF:           pdfBytes,
		Support:       s.cfg.SupportEmail,
		PasswordReset: true,
	})
}

// changeEmail godoc
//
//	@Summary	Change a user's email
//	@Tags		users
//	@Accept		json
//	@Produce	json
//	@Security	ApiKeyAuth
//	@Param		uid		path	string				true	"Username"
//	@Param		body	body	ChangeEmailRequest	true	"New email address"
//	@Success	204
//	@Failure	400	{object}	ErrorResponse
//	@Failure	500	{object}	ErrorResponse
//	@Router		/users/{uid}/email [put]
func (s *Server) changeEmail(c *gin.Context) {
	uid := c.Param("uid")
	var req ChangeEmailRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		s.badRequest(c, err)
		return
	}
	req.Email = strings.TrimSpace(req.Email)
	if err := validate.Email(req.Email); err != nil {
		s.badRequest(c, err)
		return
	}

	client, err := s.newClient()
	if err != nil {
		s.fail(c, err)
		return
	}
	defer client.Close()

	if err := client.ChangeEmail(uid, req.Email); err != nil {
		s.fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// addUserToGroups godoc
//
//	@Summary	Add a user to groups
//	@Tags		users
//	@Accept		json
//	@Produce	json
//	@Security	ApiKeyAuth
//	@Param		uid		path	string				true	"Username"
//	@Param		body	body	UserGroupsRequest	true	"Groups to add"
//	@Success	204
//	@Failure	400	{object}	ErrorResponse
//	@Failure	500	{object}	ErrorResponse
//	@Router		/users/{uid}/groups [post]
func (s *Server) addUserToGroups(c *gin.Context) {
	uid := c.Param("uid")
	var req UserGroupsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		s.badRequest(c, err)
		return
	}
	if err := validateGroups(req.Groups); err != nil {
		s.badRequest(c, err)
		return
	}

	client, err := s.newClient()
	if err != nil {
		s.fail(c, err)
		return
	}
	defer client.Close()

	for _, g := range req.Groups {
		if err := client.AddToGroup(uid, g); err != nil {
			s.fail(c, err)
			return
		}
	}
	c.Status(http.StatusNoContent)
}

// removeUserFromGroups godoc
//
//	@Summary	Remove a user from groups
//	@Tags		users
//	@Accept		json
//	@Produce	json
//	@Security	ApiKeyAuth
//	@Param		uid		path	string				true	"Username"
//	@Param		body	body	UserGroupsRequest	true	"Groups to remove from"
//	@Success	204
//	@Failure	400	{object}	ErrorResponse
//	@Failure	500	{object}	ErrorResponse
//	@Router		/users/{uid}/groups [delete]
func (s *Server) removeUserFromGroups(c *gin.Context) {
	uid := c.Param("uid")
	var req UserGroupsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		s.badRequest(c, err)
		return
	}
	if err := validateGroups(req.Groups); err != nil {
		s.badRequest(c, err)
		return
	}

	client, err := s.newClient()
	if err != nil {
		s.fail(c, err)
		return
	}
	defer client.Close()

	for _, g := range req.Groups {
		if err := client.RemoveFromGroup(uid, g); err != nil {
			s.fail(c, err)
			return
		}
	}
	c.Status(http.StatusNoContent)
}
