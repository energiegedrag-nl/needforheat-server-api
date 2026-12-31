package handlers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/energiegedrag-nl/needforheat-server-api/needforheat/authorization"
	"github.com/energiegedrag-nl/needforheat-server-api/services"
	"github.com/sirupsen/logrus"
)

// A Contextkey is the type for a context key.
type contextKey int

// AuthorizationCtxKey is the key for the authorization value that is passed to the context,
// when the authentication middleware is used.
const AuthorizationCtxKey contextKey = 0

type AuthorizationHandler struct {
	service  *services.AuthorizationService
	accounts AccountTokenChecker
}

// AccountTokenChecker knows which account tokens were replaced or revoked; see services.AccountService.NewInvitation.
type AccountTokenChecker interface {
	AcceptsAccountToken(id uint, issuedAt time.Time) (bool, error)
}

// CheckAccountTokens makes the middleware refuse (401) account tokens that were replaced or revoked.
func (h *AuthorizationHandler) CheckAccountTokens(accounts AccountTokenChecker) {
	h.accounts = accounts
}

// bearerToken returns the token in the Authorization header, or a HandlerError.
func bearerToken(r *http.Request) (string, error) {
	authHeader := r.Header.Get("Authorization")
	if authHeader == "" {
		return "", NewHandlerError(nil, "unauthorized", http.StatusUnauthorized).WithMessage("authorization header not present")
	}

	splitHeader := strings.Split(authHeader, "Bearer ")
	if len(splitHeader) != 2 || splitHeader[1] == "" {
		return "", NewHandlerError(nil, "unauthorized", http.StatusUnauthorized).WithMessage("authorization malformed")
	}
	return splitHeader[1], nil
}

// parse checks a token and returns what it allows, or a HandlerError.
func (h *AuthorizationHandler) parse(token string) (*authorization.Authorization, error) {
	auth, err := h.service.ParseTokenToAuthorization(token)
	if errors.Is(err, authorization.ErrLegacyTokenCheck) {
		// Not a 401: that would tell a device or app that its token is no good.
		return nil, NewHandlerError(err, "internal server error", http.StatusInternalServerError).WithLevel(logrus.ErrorLevel)
	}
	if err != nil {
		return nil, NewHandlerError(err, "unauthorized", http.StatusUnauthorized).WithMessage(fmt.Sprintf("error when parsing token: %s", err.Error()))
	}
	if h.accounts == nil || !auth.IsKind(authorization.AccountToken) {
		return auth, nil
	}

	var issuedAt time.Time
	if auth.Claims != nil && auth.Claims.IssuedAt != nil {
		issuedAt = auth.Claims.IssuedAt.Time
	}
	accepted, err := h.accounts.AcceptsAccountToken(auth.ID, issuedAt)
	if err != nil {
		return nil, NewHandlerError(err, "internal server error", http.StatusInternalServerError).WithLevel(logrus.ErrorLevel)
	}
	if !accepted {
		return nil, NewHandlerError(nil, "unauthorized", http.StatusUnauthorized).WithMessage("account token was replaced or revoked")
	}
	return auth, nil
}

// Create a new AuthorizationHandler.
func NewAuthorizationHandler(service *services.AuthorizationService) *AuthorizationHandler {
	return &AuthorizationHandler{
		service: service,
	}
}

func (h *AuthorizationHandler) Middleware(kind authorization.AuthKind) func(next Handler) Handler {
	return func(next Handler) Handler {
		return func(w http.ResponseWriter, r *http.Request) error {
			token, err := bearerToken(r)
			if err != nil {
				return err
			}

			auth, err := h.parse(token)
			if err != nil {
				return err
			}

			if !auth.IsKind(kind) {
				return NewHandlerError(nil, "unauthorized", http.StatusUnauthorized).WithMessage("incorrect authorization kind was used to access route")
			}

			// Add the value of audience to the HTTP context with key AuthenticatedID.
			authCtx := context.WithValue(r.Context(), AuthorizationCtxKey, auth)
			r = r.WithContext(authCtx)

			return next(w, r)
		}
	}
}

func (h *AuthorizationHandler) DoubleMiddleware(kind1, kind2 authorization.AuthKind) func(next Handler) Handler {
	return func(next Handler) Handler {
		return func(w http.ResponseWriter, r *http.Request) error {
			token, err := bearerToken(r)
			if err != nil {
				return err
			}

			auth, err := h.parse(token)
			if err != nil {
				return err
			}

			if !auth.IsKind(kind1) && !auth.IsKind(kind2) {
				return NewHandlerError(nil, "unauthorized", http.StatusUnauthorized).WithMessage("incorrect authorization kind was used to access route")
			}

			// Add the value of audience to the HTTP context with key AuthenticatedID.
			authCtx := context.WithValue(r.Context(), AuthorizationCtxKey, auth)
			r = r.WithContext(authCtx)

			return next(w, r)
		}
	}
}
