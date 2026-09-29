package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"scriberr/internal/auth"
	"scriberr/internal/models"
	"scriberr/pkg/logger"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// TOP: optional single sign-on from another in-house system (e.g. an employee portal).
//
// The employee system signs a 60-second, single-use ticket and redirects the browser
// to GET /sso?ticket=... . The ticket format is shared with the other TOP systems
// (tutoring, league, club):
//
//	base64url(JSON payload) + "." + base64url(HMAC-SHA256(payload, STAFF_SSO_SECRET))
//
// Users are matched by the employee-system username (User.SSOSubject) and created on
// first sign-in. Admin status follows the employee system on every sign-in.

const (
	staffSSOSecretMinLength = 32
	staffSSOTicketTTL       = 60 * time.Second
	staffSSOClockSkew       = 5 * time.Second
	staffSSOMaxTicketLength = 4096
)

type staffSSOPayload struct {
	V        int    `json:"v"`
	JTI      string `json:"jti"`
	IAT      int64  `json:"iat"` // milliseconds since epoch
	EmpNo    string `json:"empNo"`
	Username string `json:"username"`
	Name     string `json:"name"`
	Role     string `json:"role"`
	IsAdmin  int    `json:"isAdmin"`
}

var errStaffSSOTicket = errors.New("invalid ticket")

// staffSSOReplay remembers used ticket IDs until they could no longer be valid.
type staffSSOReplay struct {
	mu   sync.Mutex
	seen map[string]time.Time
}

var usedStaffSSOTickets = &staffSSOReplay{seen: map[string]time.Time{}}

// claim records jti and reports false if it was already used.
func (r *staffSSOReplay) claim(jti string, now time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for k, exp := range r.seen {
		if now.After(exp) {
			delete(r.seen, k)
		}
	}
	if _, used := r.seen[jti]; used {
		return false
	}
	r.seen[jti] = now.Add(staffSSOTicketTTL + 2*staffSSOClockSkew)
	return true
}

func staffSSOSecret() (string, error) {
	secret := strings.TrimSpace(os.Getenv("STAFF_SSO_SECRET"))
	if secret == "" {
		return "", errors.New("STAFF_SSO_SECRET is not set")
	}
	if len(secret) < staffSSOSecretMinLength {
		return "", fmt.Errorf("STAFF_SSO_SECRET must be at least %d characters", staffSSOSecretMinLength)
	}
	return secret, nil
}

// verifyStaffSSOTicket checks signature and freshness. It does not consume the jti.
func verifyStaffSSOTicket(ticket, secret string, now time.Time) (*staffSSOPayload, error) {
	if ticket == "" || len(ticket) > staffSSOMaxTicketLength {
		return nil, errStaffSSOTicket
	}
	parts := strings.Split(ticket, ".")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return nil, errStaffSSOTicket
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(parts[0]))
	expected := mac.Sum(nil)
	got, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || !hmac.Equal(got, expected) {
		return nil, errStaffSSOTicket
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, errStaffSSOTicket
	}
	var p staffSSOPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, errStaffSSOTicket
	}
	if p.V != 1 || p.JTI == "" || strings.TrimSpace(p.Username) == "" {
		return nil, errStaffSSOTicket
	}
	issued := time.UnixMilli(p.IAT)
	if issued.After(now.Add(staffSSOClockSkew)) || now.Sub(issued) > staffSSOTicketTTL {
		return nil, errStaffSSOTicket
	}
	return &p, nil
}

// provisionStaffUser finds or creates the local account for an employee-system user
// and syncs name, employee number and admin status.
func provisionStaffUser(db *gorm.DB, p *staffSSOPayload) (*models.User, error) {
	subject := strings.TrimSpace(p.Username)
	empNo := strings.TrimSpace(p.EmpNo)
	name := strings.TrimSpace(p.Name)
	isAdmin := p.IsAdmin == 1

	var user models.User
	err := db.Where("sso_subject = ?", subject).First(&user).Error
	if err == nil {
		user.IsAdmin = isAdmin
		user.EmpNo = optionalString(empNo)
		user.DisplayName = optionalString(name)
		if err := db.Model(&user).Select("is_admin", "emp_no", "display_name").Updates(&user).Error; err != nil {
			return nil, err
		}
		return &user, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}

	username, err := freeStaffUsername(db, subject)
	if err != nil {
		return nil, err
	}
	// SSO accounts never sign in with a password; store an unguessable hash.
	hashed, err := auth.HashPassword(generateSecureAPIKey(48))
	if err != nil {
		return nil, err
	}
	user = models.User{
		Username:    username,
		Password:    hashed,
		IsAdmin:     isAdmin,
		SSOSubject:  &subject,
		EmpNo:       optionalString(empNo),
		DisplayName: optionalString(name),
	}
	if err := db.Create(&user).Error; err != nil {
		return nil, err
	}
	return &user, nil
}

// freeStaffUsername avoids clashing with a local account of the same name.
func freeStaffUsername(db *gorm.DB, subject string) (string, error) {
	for _, candidate := range []string{subject, "staff-" + subject} {
		if len(candidate) > 50 {
			candidate = candidate[:50]
		}
		var n int64
		if err := db.Model(&models.User{}).Where("username = ?", candidate).Count(&n).Error; err != nil {
			return "", err
		}
		if n == 0 {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("no free username for %q", subject)
}

func optionalString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// StaffSSO handles GET /sso?ticket=... from the employee system.
func (h *Handler) StaffSSO(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Referrer-Policy", "no-referrer")

	secret, err := staffSSOSecret()
	if err != nil {
		logger.Error("Staff SSO is not configured", "error", err)
		renderSSOError(c, http.StatusServiceUnavailable, "單一登入尚未設定，請聯絡系統管理員。")
		return
	}

	now := time.Now()
	payload, err := verifyStaffSSOTicket(c.Query("ticket"), secret, now)
	if err != nil {
		renderSSOError(c, http.StatusUnauthorized, "登入連結無效或已過期，請回到原本的系統重新點選入口。")
		return
	}
	if !usedStaffSSOTickets.claim(payload.JTI, now) {
		renderSSOError(c, http.StatusUnauthorized, "這個登入連結已經用過了，請回到原本的系統重新點選入口。")
		return
	}

	user, err := provisionStaffUser(h.userRepo.DB(), payload)
	if err != nil {
		logger.Error("Staff SSO provisioning failed", "subject", payload.Username, "error", err)
		renderSSOError(c, http.StatusInternalServerError, "建立帳號時發生錯誤，請稍後再試或聯絡系統管理員。")
		return
	}
	if err := h.issueRefreshToken(c, user.ID); err != nil {
		logger.Error("Staff SSO session failed", "user_id", user.ID, "error", err)
		renderSSOError(c, http.StatusInternalServerError, "建立登入工作階段失敗，請稍後再試。")
		return
	}
	logger.Info("Staff SSO sign-in", "user_id", user.ID, "subject", payload.Username, "admin", user.IsAdmin)

	// The SPA sees ?sso=1, drops any token of a previous user and exchanges the
	// refresh cookie for an access token.
	c.Redirect(http.StatusFound, "/?sso=1")
}

func renderSSOError(c *gin.Context, status int, message string) {
	page := `<!doctype html><html lang="zh-Hant-TW"><head><meta charset="utf-8">` +
		`<meta name="viewport" content="width=device-width, initial-scale=1">` +
		`<title>會議記錄系統</title></head>` +
		`<body style="font-family:system-ui,sans-serif;max-width:32rem;margin:15vh auto;padding:0 1rem;line-height:1.6">` +
		`<h1 style="font-size:1.25rem">無法登入會議記錄系統</h1><p>` + html.EscapeString(message) + `</p></body></html>`
	c.Data(status, "text/html; charset=utf-8", []byte(page))
}
