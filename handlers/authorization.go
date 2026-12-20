package handlers

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/energiegedrag-nl/needforheat-server-api/needforheat/authorization"
	"github.com/energiegedrag-nl/needforheat-server-api/services"
)

// A Contextkey is the type for a context key.
type contextKey int

// AuthorizationCtxKey is the key for the authorization value that is passed to the context,
// when the authentication middleware is used.
const AuthorizationCtxKey contextKey = 0

type AuthorizationHandler struct {
	service *services.AuthorizationService
	devices DeviceTokenChecker
}

// DeviceTokenChecker knows which device tokens were replaced; see device.Device.TokensValidFrom.
type DeviceTokenChecker interface {
	AcceptsDeviceToken(id uint, issuedAt time.Time) (bool, error)
}

// CheckDeviceTokens makes the middleware refuse (401) device tokens that were replaced by a later activation.
func (h *AuthorizationHandler) CheckDeviceTokens(devices DeviceTokenChecker) {
	h.devices = devices
}

// parse checks a token and returns what it allows, or a HandlerError.
func (h *AuthorizationHandler) parse(token string) (*authorization.Authorization, error) {
	auth, err := h.service.ParseTokenToAuthorization(token)
	if err != nil {
		return nil, NewHandlerError(err, "unauthorized", http.StatusUnauthorized).WithMessage(fmt.Sprintf("error when parsing token: %s", err.Error()))
	}
	if h.devices == nil || !auth.IsKind(authorization.DeviceToken) {
		return auth, nil
	}

	var issuedAt time.Time
	if auth.Claims != nil && auth.Claims.IssuedAt != nil {
		issuedAt = auth.Claims.IssuedAt.Time
	}
	accepted, err := h.devices.AcceptsDeviceToken(auth.ID, issuedAt)
	if err != nil {
		return nil, NewHandlerError(err, "internal server error", http.StatusInternalServerError)
	}
	if !accepted {
		return nil, NewHandlerError(nil, "unauthorized", http.StatusUnauthorized).WithMessage("device token was replaced by a later activation")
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
			authHeader := r.Header.Get("Authorization")
			if authHeader == "" {
				return NewHandlerError(nil, "unauthorized", http.StatusUnauthorized).WithMessage("authorization header not present")
			}

			splitHeader := strings.Split(authHeader, "Bearer ")
			if len(splitHeader) != 2 {
				return NewHandlerError(nil, "unauthorized", http.StatusUnauthorized).WithMessage("authorization malformed")
			}

			authHeader = splitHeader[1]
			if authHeader == "" {
				return NewHandlerError(nil, "unauthorized", http.StatusUnauthorized).WithMessage("authorization malformed")
			}

			auth, err := h.parse(authHeader)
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
			authHeader := r.Header.Get("Authorization")
			if authHeader == "" {
				return NewHandlerError(nil, "unauthorized", http.StatusUnauthorized).WithMessage("authorization header not present")
			}

			splitHeader := strings.Split(authHeader, "Bearer ")
			if len(splitHeader) != 2 {
				return NewHandlerError(nil, "unauthorized", http.StatusUnauthorized).WithMessage("authorization malformed")
			}

			authHeader = splitHeader[1]
			if authHeader == "" {
				return NewHandlerError(nil, "unauthorized", http.StatusUnauthorized).WithMessage("authorization malformed")
			}

			auth, err := h.parse(authHeader)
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
