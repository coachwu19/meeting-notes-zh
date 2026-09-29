package tests

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"

	"scriberr/internal/models"

	"github.com/stretchr/testify/assert"
)

// TOP multi-user access rules: a normal user only sees their own recordings (and
// everything attached to them); admins see everyone's; not-permitted looks like 404.

// requestAs sends a request authenticated with the given JWT (or API key when apiKey is true).
func (suite *APIHandlerTestSuite) requestAs(credential string, apiKey bool, method, path string, body interface{}) *httptest.ResponseRecorder {
	var req *http.Request
	if body != nil {
		jsonBody, _ := json.Marshal(body)
		req, _ = http.NewRequest(method, path, bytes.NewBuffer(jsonBody))
		req.Header.Set("Content-Type", "application/json")
	} else {
		req, _ = http.NewRequest(method, path, nil)
	}
	if apiKey {
		req.Header.Set("X-API-Key", credential)
	} else {
		req.Header.Set("Authorization", "Bearer "+credential)
	}
	w := httptest.NewRecorder()
	suite.router.ServeHTTP(w, req)
	return w
}

func listedJobIDs(suite *APIHandlerTestSuite, w *httptest.ResponseRecorder) map[string]map[string]interface{} {
	assert.Equal(suite.T(), http.StatusOK, w.Code)
	var resp struct {
		Jobs []map[string]interface{} `json:"jobs"`
	}
	assert.NoError(suite.T(), json.Unmarshal(w.Body.Bytes(), &resp))
	ids := make(map[string]map[string]interface{})
	for _, j := range resp.Jobs {
		ids[j["id"].(string)] = j
	}
	return ids
}

func (suite *APIHandlerTestSuite) TestMultiUserCannotReachOtherUsersRecording() {
	_, tokenA := suite.helper.CreateTestUser(suite.T(), "user-a", false)
	userB, tokenB := suite.helper.CreateTestUser(suite.T(), "user-b", false)

	jobB := suite.helper.CreateTestTranscriptionJobFor(suite.T(), "B's meeting", userB.ID)
	noteB := suite.helper.CreateTestNote(suite.T(), jobB.ID)
	sessionB := suite.helper.CreateTestChatSession(suite.T(), jobB.ID)

	notFound := []struct{ method, path string }{
		{"GET", "/api/v1/transcription/" + jobB.ID},
		{"GET", "/api/v1/transcription/" + jobB.ID + "/status"},
		{"GET", "/api/v1/transcription/" + jobB.ID + "/audio"},
		{"GET", "/api/v1/transcription/" + jobB.ID + "/transcript"},
		{"GET", "/api/v1/transcription/" + jobB.ID + "/execution"},
		{"GET", "/api/v1/transcription/" + jobB.ID + "/logs"},
		{"GET", "/api/v1/transcription/" + jobB.ID + "/merge-status"},
		{"GET", "/api/v1/transcription/" + jobB.ID + "/track-progress"},
		{"GET", "/api/v1/transcription/" + jobB.ID + "/summary"},
		{"GET", "/api/v1/transcription/" + jobB.ID + "/notes"},
		{"GET", "/api/v1/transcription/" + jobB.ID + "/speakers"},
		{"POST", "/api/v1/transcription/" + jobB.ID + "/start"},
		{"POST", "/api/v1/transcription/" + jobB.ID + "/kill"},
		{"GET", "/api/v1/notes/" + noteB.ID},
		{"DELETE", "/api/v1/notes/" + noteB.ID},
		{"GET", "/api/v1/chat/transcriptions/" + jobB.ID + "/sessions"},
		{"GET", "/api/v1/chat/sessions/" + sessionB.ID},
		{"POST", "/api/v1/chat/sessions/" + sessionB.ID + "/title/auto"},
		{"DELETE", "/api/v1/chat/sessions/" + sessionB.ID},
		{"GET", "/api/v1/events/?job_id=" + jobB.ID},
		{"DELETE", "/api/v1/transcription/" + jobB.ID},
	}
	for _, ep := range notFound {
		w := suite.requestAs(tokenA, false, ep.method, ep.path, nil)
		assert.Equal(suite.T(), http.StatusNotFound, w.Code, "%s %s should look like not found", ep.method, ep.path)
	}

	// Requests with a body
	withBody := []struct {
		method, path string
		body         interface{}
	}{
		{"PUT", "/api/v1/transcription/" + jobB.ID + "/title", map[string]string{"title": "hijacked"}},
		{"POST", "/api/v1/transcription/" + jobB.ID + "/notes", map[string]interface{}{"start_word_index": 0, "end_word_index": 1, "start_time": 0, "end_time": 1, "quote": "q", "content": "c"}},
		{"POST", "/api/v1/transcription/" + jobB.ID + "/speakers", map[string]interface{}{"mappings": []map[string]string{{"original_speaker": "SPEAKER_00", "custom_name": "x"}}}},
		{"PUT", "/api/v1/notes/" + noteB.ID, map[string]string{"content": "hijacked"}},
		{"POST", "/api/v1/chat/sessions", map[string]string{"transcription_id": jobB.ID, "model": "gpt-4"}},
		{"POST", "/api/v1/chat/sessions/" + sessionB.ID + "/messages", map[string]string{"content": "hi"}},
		{"PUT", "/api/v1/chat/sessions/" + sessionB.ID + "/title", map[string]string{"title": "hijacked"}},
		{"POST", "/api/v1/summarize/", map[string]string{"model": "gpt-4", "content": "x", "transcription_id": jobB.ID}},
	}
	for _, ep := range withBody {
		w := suite.requestAs(tokenA, false, ep.method, ep.path, ep.body)
		assert.Equal(suite.T(), http.StatusNotFound, w.Code, "%s %s should look like not found", ep.method, ep.path)
	}

	// Nothing of B's was changed or deleted
	var job models.TranscriptionJob
	assert.NoError(suite.T(), suite.helper.DB.First(&job, "id = ?", jobB.ID).Error)
	assert.Equal(suite.T(), "B's meeting", *job.Title)
	var note models.Note
	assert.NoError(suite.T(), suite.helper.DB.First(&note, "id = ?", noteB.ID).Error)
	assert.Equal(suite.T(), "Test note content", note.Content)
	var sessionCount int64
	suite.helper.DB.Model(&models.ChatSession{}).Where("id = ?", sessionB.ID).Count(&sessionCount)
	assert.Equal(suite.T(), int64(1), sessionCount)

	// The owner still has access
	w := suite.requestAs(tokenB, false, "GET", "/api/v1/transcription/"+jobB.ID, nil)
	assert.Equal(suite.T(), http.StatusOK, w.Code)
	w = suite.requestAs(tokenB, false, "GET", "/api/v1/notes/"+noteB.ID, nil)
	assert.Equal(suite.T(), http.StatusOK, w.Code)
	w = suite.requestAs(tokenB, false, "GET", "/api/v1/chat/sessions/"+sessionB.ID, nil)
	assert.Equal(suite.T(), http.StatusOK, w.Code)
}

func (suite *APIHandlerTestSuite) TestMultiUserListIsScopedAndAdminSeesAll() {
	userA, tokenA := suite.helper.CreateTestUser(suite.T(), "user-a", false)
	userB, _ := suite.helper.CreateTestUser(suite.T(), "user-b", false)
	displayName := "B 的名字"
	suite.helper.DB.Model(userB).Update("display_name", displayName)

	jobA := suite.helper.CreateTestTranscriptionJobFor(suite.T(), "A's meeting", userA.ID)
	jobB := suite.helper.CreateTestTranscriptionJobFor(suite.T(), "B's meeting", userB.ID)

	ids := listedJobIDs(suite, suite.requestAs(tokenA, false, "GET", "/api/v1/transcription/list?limit=100", nil))
	assert.Contains(suite.T(), ids, jobA.ID)
	assert.NotContains(suite.T(), ids, jobB.ID)
	assert.NotContains(suite.T(), ids[jobA.ID], "owner_name", "owner names are only listed for admins")

	// Search keeps working inside the user's scope
	ids = listedJobIDs(suite, suite.requestAs(tokenA, false, "GET", "/api/v1/transcription/list?q=meeting", nil))
	assert.Len(suite.T(), ids, 1)

	// Admin sees everyone's recordings with the owner's name
	ids = listedJobIDs(suite, suite.requestAs(suite.helper.TestToken, false, "GET", "/api/v1/transcription/list?limit=100", nil))
	assert.Contains(suite.T(), ids, jobA.ID)
	assert.Contains(suite.T(), ids, jobB.ID)
	assert.Equal(suite.T(), "user-a", ids[jobA.ID]["owner_name"])
	assert.Equal(suite.T(), displayName, ids[jobB.ID]["owner_name"])

	// Admin can act on another user's recording
	w := suite.requestAs(suite.helper.TestToken, false, "GET", "/api/v1/transcription/"+jobB.ID, nil)
	assert.Equal(suite.T(), http.StatusOK, w.Code)
	w = suite.requestAs(suite.helper.TestToken, false, "GET", "/api/v1/transcription/"+jobB.ID+"/notes", nil)
	assert.Equal(suite.T(), http.StatusOK, w.Code)
	w = suite.requestAs(suite.helper.TestToken, false, "PUT", "/api/v1/transcription/"+jobB.ID+"/title", map[string]string{"title": "renamed by admin"})
	assert.Equal(suite.T(), http.StatusOK, w.Code)
	w = suite.requestAs(suite.helper.TestToken, false, "DELETE", "/api/v1/transcription/"+jobB.ID, nil)
	assert.Equal(suite.T(), http.StatusOK, w.Code)
}

func (suite *APIHandlerTestSuite) TestMultiUserUploadIsOwnedByUploader() {
	userA, tokenA := suite.helper.CreateTestUser(suite.T(), "user-a", false)

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, err := writer.CreateFormFile("audio", "meeting.mp3")
	assert.NoError(suite.T(), err)
	_, _ = part.Write([]byte("dummy audio"))
	_ = writer.WriteField("title", "A's upload")
	assert.NoError(suite.T(), writer.Close())

	req, _ := http.NewRequest("POST", "/api/v1/transcription/upload", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+tokenA)
	w := httptest.NewRecorder()
	suite.router.ServeHTTP(w, req)
	assert.Equal(suite.T(), http.StatusOK, w.Code)

	var created models.TranscriptionJob
	assert.NoError(suite.T(), json.Unmarshal(w.Body.Bytes(), &created))
	var stored models.TranscriptionJob
	assert.NoError(suite.T(), suite.helper.DB.First(&stored, "id = ?", created.ID).Error)
	if assert.NotNil(suite.T(), stored.UserID) {
		assert.Equal(suite.T(), userA.ID, *stored.UserID)
	}
}

func (suite *APIHandlerTestSuite) TestMultiUserAPIKeyActsAsOwner() {
	userA, tokenA := suite.helper.CreateTestUser(suite.T(), "user-a", false)
	userB, _ := suite.helper.CreateTestUser(suite.T(), "user-b", false)
	jobA := suite.helper.CreateTestTranscriptionJobFor(suite.T(), "A's meeting", userA.ID)
	jobB := suite.helper.CreateTestTranscriptionJobFor(suite.T(), "B's meeting", userB.ID)

	// A creates a key through the API; it is owned by A
	w := suite.requestAs(tokenA, false, "POST", "/api/v1/api-keys/", map[string]string{"name": "A's key"})
	assert.Equal(suite.T(), http.StatusOK, w.Code)
	var key models.APIKey
	assert.NoError(suite.T(), json.Unmarshal(w.Body.Bytes(), &key))
	if assert.NotNil(suite.T(), key.UserID) {
		assert.Equal(suite.T(), userA.ID, *key.UserID)
	}

	ids := listedJobIDs(suite, suite.requestAs(key.Key, true, "GET", "/api/v1/transcription/list?limit=100", nil))
	assert.Contains(suite.T(), ids, jobA.ID)
	assert.NotContains(suite.T(), ids, jobB.ID)

	w = suite.requestAs(key.Key, true, "GET", "/api/v1/transcription/"+jobA.ID, nil)
	assert.Equal(suite.T(), http.StatusOK, w.Code)
	w = suite.requestAs(key.Key, true, "GET", "/api/v1/transcription/"+jobB.ID, nil)
	assert.Equal(suite.T(), http.StatusNotFound, w.Code)

	// A only lists and deletes their own keys
	w = suite.requestAs(tokenA, false, "GET", "/api/v1/api-keys/", nil)
	assert.Equal(suite.T(), http.StatusOK, w.Code)
	assert.NotContains(suite.T(), w.Body.String(), suite.helper.TestAPIKey[:8])
	assert.Contains(suite.T(), w.Body.String(), key.Key[:8])

	var adminKey models.APIKey
	assert.NoError(suite.T(), suite.helper.DB.First(&adminKey, "key = ?", suite.helper.TestAPIKey).Error)
	w = suite.requestAs(tokenA, false, "DELETE", fmt.Sprintf("/api/v1/api-keys/%d", adminKey.ID), nil)
	assert.Equal(suite.T(), http.StatusNotFound, w.Code)
	assert.NoError(suite.T(), suite.helper.DB.First(&adminKey, adminKey.ID).Error)
	assert.True(suite.T(), adminKey.IsActive)
}

func (suite *APIHandlerTestSuite) TestMultiUserInstanceSettingsAreAdminOnly() {
	_, tokenA := suite.helper.CreateTestUser(suite.T(), "user-a", false)

	forbidden := []struct {
		method, path string
		body         interface{}
	}{
		{"POST", "/api/v1/llm/config", map[string]interface{}{"provider": "openai", "api_key": "sk-test", "is_active": true}},
		{"GET", "/api/v1/admin/queue/stats", nil},
		{"POST", "/api/v1/summaries/", map[string]string{"name": "t", "prompt": "p"}},
		{"POST", "/api/v1/summaries/settings", map[string]string{"default_model": "gpt-4"}},
		{"POST", "/api/v1/profiles/", map[string]string{"name": "p"}},
	}
	for _, ep := range forbidden {
		w := suite.requestAs(tokenA, false, ep.method, ep.path, ep.body)
		assert.Equal(suite.T(), http.StatusForbidden, w.Code, "%s %s should be admin only", ep.method, ep.path)
	}

	// Reading shared settings stays open, and never exposes the raw LLM key
	w := suite.requestAs(tokenA, false, "GET", "/api/v1/llm/config", nil)
	assert.Equal(suite.T(), http.StatusOK, w.Code)
	assert.NotContains(suite.T(), w.Body.String(), "test-api-key")
	w = suite.requestAs(tokenA, false, "GET", "/api/v1/summaries/", nil)
	assert.Equal(suite.T(), http.StatusOK, w.Code)
	w = suite.requestAs(tokenA, false, "GET", "/api/v1/profiles/", nil)
	assert.Equal(suite.T(), http.StatusOK, w.Code)

	// Admin may change instance settings
	w = suite.requestAs(suite.helper.TestToken, false, "POST", "/api/v1/llm/config", map[string]interface{}{"provider": "openai", "api_key": "sk-test", "is_active": true})
	assert.Equal(suite.T(), http.StatusOK, w.Code)
}

func (suite *APIHandlerTestSuite) TestMultiUserAuthMe() {
	userA, tokenA := suite.helper.CreateTestUser(suite.T(), "user-a", false)

	w := suite.requestAs(tokenA, false, "GET", "/api/v1/auth/me", nil)
	assert.Equal(suite.T(), http.StatusOK, w.Code)
	var me map[string]interface{}
	assert.NoError(suite.T(), json.Unmarshal(w.Body.Bytes(), &me))
	assert.Equal(suite.T(), float64(userA.ID), me["id"])
	assert.Equal(suite.T(), "user-a", me["username"])
	assert.Equal(suite.T(), false, me["is_admin"])

	w = suite.requestAs(suite.helper.TestAPIKey, true, "GET", "/api/v1/auth/me", nil)
	assert.Equal(suite.T(), http.StatusOK, w.Code)
	assert.True(suite.T(), strings.Contains(w.Body.String(), `"is_admin":true`))

	w = suite.requestAs("", false, "GET", "/api/v1/auth/me", nil)
	assert.Equal(suite.T(), http.StatusUnauthorized, w.Code)
}
