package handler

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/labstack/echo/v4"
	"gorm.io/gorm"

	"drafty3/store"
)

// request context key set by Identity
const ctxActor = "auth_actor"

// ClientIDHeader carries the random id the app keeps in the browser's localStorage
const ClientIDHeader = "X-Drafty-Client"

// a client id is a random token the app generates, e.g. a UUID
var clientIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{16,128}$`)

// a session ends after this long without an interaction; the next interaction starts a new one
const sessionTimeout = 20 * time.Minute

// actor is who made an interaction: a person's browser or an agent
type actor struct {
	SessionID int64
	UserID    int64
	Kind      string
}

// HashToken returns the stored form of an agent key or client id
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// isInteraction reports whether a request records something (and so counts as activity)
func isInteraction(c echo.Context) bool {
	return c.Request().Method == http.MethodPost
}

// Identity works out who is making each interaction and which session it belongs to.
// Agents send "Authorization: Bearer <key>"; people's browsers send their client id header.
// Reads (GET) don't count as activity, so they don't create or extend anything.
func Identity(usersDB *gorm.DB) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			header := c.Request().Header.Get(echo.HeaderAuthorization)

			var who actor
			var err error
			switch {
			case strings.HasPrefix(header, "Bearer "):
				who, err = identifyAgent(c, usersDB, strings.TrimPrefix(header, "Bearer "))
			case isInteraction(c):
				who, err = identifyHuman(c, usersDB)
			default:
				return next(c)
			}

			if err != nil {
				var httpErr *echo.HTTPError
				if errors.As(err, &httpErr) {
					return c.JSON(httpErr.Code, echo.Map{"error": httpErr.Message})
				}
				c.Logger().Errorf("identify request: %v", err)
				return c.JSON(http.StatusInternalServerError, echo.Map{"error": "failed to identify request"})
			}

			c.Set(ctxActor, who)
			return next(c)
		}
	}
}

// identifyAgent checks the agent's key and, for interactions, its session
func identifyAgent(c echo.Context, usersDB *gorm.DB, rawKey string) (actor, error) {
	var key store.AgentKey
	if err := usersDB.Where("keyHash = ? AND active = 1", HashToken(rawKey)).Take(&key).Error; err != nil {
		return actor{}, echo.NewHTTPError(http.StatusUnauthorized, "invalid agent key")
	}

	who := actor{UserID: key.IDUser, Kind: store.KindAgent}
	if !isInteraction(c) {
		return who, nil
	}

	session, err := activeSession(usersDB, key.IDUser)
	if err != nil {
		return who, err
	}
	who.SessionID = session.IDSession
	return who, nil
}

// identifyHuman finds or creates the person's user from their client id
func identifyHuman(c echo.Context, usersDB *gorm.DB) (actor, error) {
	clientID := c.Request().Header.Get(ClientIDHeader)
	if !clientIDPattern.MatchString(clientID) {
		return actor{}, echo.NewHTTPError(http.StatusBadRequest, "missing or invalid client id")
	}

	user, err := userForClientID(usersDB, HashToken(clientID))
	if err != nil {
		return actor{}, err
	}

	session, err := activeSession(usersDB, user.IDUser)
	if err != nil {
		return actor{}, err
	}

	return actor{SessionID: session.IDSession, UserID: user.IDUser, Kind: store.KindHuman}, nil
}

// userForClientID returns the user for a client id, creating one the first time it's seen
func userForClientID(usersDB *gorm.DB, tokenHash string) (store.User, error) {
	var user store.User
	err := usersDB.Where("clientToken = ?", tokenHash).Take(&user).Error
	if err == nil {
		return user, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return user, err
	}

	user = store.User{Kind: store.KindHuman, ClientToken: &tokenHash}
	if err := usersDB.Omit("createdAt").Create(&user).Error; err != nil {
		// another request with the same new id got there first
		if lookupErr := usersDB.Where("clientToken = ?", tokenHash).Take(&user).Error; lookupErr == nil {
			return user, nil
		}
		return user, err
	}
	return user, nil
}

// activeSession extends the user's latest session if it hasn't timed out, otherwise starts a new one;
// in one transaction so simultaneous interactions can't each start a session
func activeSession(usersDB *gorm.DB, userID int64) (store.Session, error) {
	var session store.Session
	err := usersDB.Transaction(func(tx *gorm.DB) error {
		now := time.Now()

		err := tx.Where("idUser = ?", userID).Order("idSession DESC").Take(&session).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}

		// still active: push the expiry out from this interaction
		if err == nil {
			if end, parseErr := store.ParseStamp(session.End); parseErr == nil && now.Before(end) {
				session.End = store.Stamp(now.Add(sessionTimeout))
				return tx.Model(&store.Session{}).Where("idSession = ?", session.IDSession).Update("end", session.End).Error
			}
		}

		// timed out or none yet: start a new session
		session = store.Session{
			IDUser: userID,
			Start:  store.Stamp(now),
			End:    store.Stamp(now.Add(sessionTimeout)),
		}
		return tx.Create(&session).Error
	})
	return session, err
}

// getActor returns who Identity found for this interaction
func getActor(c echo.Context) (actor, error) {
	who, ok := c.Get(ctxActor).(actor)
	if !ok || who.SessionID == 0 {
		return who, echo.NewHTTPError(http.StatusUnauthorized, "no active session")
	}
	return who, nil
}

// getHuman is getActor for the routes only people may use: agents can raise flags but never edit
func getHuman(c echo.Context) (actor, error) {
	who, err := getActor(c)
	if err != nil {
		return who, err
	}
	if who.Kind != store.KindHuman {
		return who, echo.NewHTTPError(http.StatusForbidden, "agents can raise flags but can't edit data")
	}
	return who, nil
}

// CreateSession returns the caller's user and session, starting them if needed
func CreateSession(c echo.Context) error {
	who, err := getActor(c)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, echo.Map{"idUser": who.UserID, "idSession": who.SessionID})
}
