package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"testing"
	"time"

	"scriberr/internal/models"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

const testSSOSecret = "0123456789abcdef0123456789abcdef-test"

// signTicket builds a ticket exactly like the employee system (src/tutoring.js).
func signTicket(t *testing.T, secret string, p map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	body := base64.RawURLEncoding.EncodeToString(raw)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	return body + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func payload(now time.Time, jti, username string, isAdmin int) map[string]any {
	return map[string]any{
		"v": 1, "jti": jti, "iat": now.UnixMilli(),
		"empNo": "T001", "username": username, "name": "王小明", "role": "staff", "isAdmin": isAdmin,
	}
}

func TestVerifyStaffSSOTicket(t *testing.T) {
	now := time.Now()
	good := signTicket(t, testSSOSecret, payload(now, "j1", "wang", 0))

	p, err := verifyStaffSSOTicket(good, testSSOSecret, now)
	if err != nil || p.Username != "wang" || p.Name != "王小明" {
		t.Fatalf("valid ticket rejected: %v %+v", err, p)
	}

	cases := map[string]string{
		"wrong secret": signTicket(t, testSSOSecret+"x", payload(now, "j2", "wang", 0)),
		"expired":      signTicket(t, testSSOSecret, payload(now.Add(-61*time.Second), "j3", "wang", 0)),
		"future":       signTicket(t, testSSOSecret, payload(now.Add(30*time.Second), "j4", "wang", 0)),
		"no username":  signTicket(t, testSSOSecret, payload(now, "j5", "  ", 0)),
		"no jti":       signTicket(t, testSSOSecret, payload(now, "", "wang", 0)),
		"empty":        "",
		"no dot":       "abc",
		"bad base64":   "!!!.???",
	}
	tampered := []byte(good)
	tampered[3] ^= 1
	cases["tampered body"] = string(tampered)
	wrongVersion := payload(now, "j6", "wang", 0)
	wrongVersion["v"] = 2
	cases["wrong version"] = signTicket(t, testSSOSecret, wrongVersion)

	for name, ticket := range cases {
		if _, err := verifyStaffSSOTicket(ticket, testSSOSecret, now); err == nil {
			t.Errorf("%s: ticket accepted", name)
		}
	}
}

func TestStaffSSOReplay(t *testing.T) {
	r := &staffSSOReplay{seen: map[string]time.Time{}}
	now := time.Now()
	if !r.claim("a", now) {
		t.Fatal("first use rejected")
	}
	if r.claim("a", now.Add(10*time.Second)) {
		t.Fatal("replay accepted")
	}
	if !r.claim("b", now) {
		t.Fatal("other ticket rejected")
	}
}

func TestProvisionStaffUser(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.User{}); err != nil {
		t.Fatal(err)
	}
	// A local account already uses the name "wang".
	if err := db.Create(&models.User{Username: "wang", Password: "x", IsAdmin: true}).Error; err != nil {
		t.Fatal(err)
	}

	p := &staffSSOPayload{V: 1, JTI: "j", Username: "wang", Name: "王小明", EmpNo: "T001", IsAdmin: 0}
	u, err := provisionStaffUser(db, p)
	if err != nil {
		t.Fatal(err)
	}
	if u.Username != "staff-wang" || u.SSOSubject == nil || *u.SSOSubject != "wang" || u.IsAdmin {
		t.Fatalf("unexpected new user: %+v", u)
	}

	// Second sign-in reuses the account and follows the employee system's admin flag.
	p.IsAdmin = 1
	p.Name = "王大明"
	again, err := provisionStaffUser(db, p)
	if err != nil {
		t.Fatal(err)
	}
	if again.ID != u.ID || !again.IsAdmin || again.DisplayName == nil || *again.DisplayName != "王大明" {
		t.Fatalf("resync failed: %+v", again)
	}

	// Demotion is synced too.
	p.IsAdmin = 0
	demoted, err := provisionStaffUser(db, p)
	if err != nil {
		t.Fatal(err)
	}
	var stored models.User
	db.First(&stored, demoted.ID)
	if stored.IsAdmin {
		t.Fatal("admin flag not removed")
	}
}
