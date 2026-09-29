package api

import (
	"net/http"

	"scriberr/internal/models"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// TOP multi-user access rules.
//
// Every recording (TranscriptionJob) has an owner (UserID). A normal user can only
// see and act on their own recordings and everything hanging off them (transcript,
// audio, summaries, notes, chat sessions, speaker mappings, logs, execution data).
// Admins can see and act on everyone's. Anything a user is not allowed to see is
// reported as 404, never 403, so existence is not leaked.

// Actor is the authenticated user behind the current request.
type Actor struct {
	UserID  uint
	IsAdmin bool
}

// CanAccessJob reports whether the actor may see the given recording.
func (a Actor) CanAccessJob(job *models.TranscriptionJob) bool {
	if job == nil {
		return false
	}
	if a.IsAdmin {
		return true
	}
	return job.UserID != nil && *job.UserID == a.UserID
}

// ScopeJobs restricts a query on transcription_jobs to what the actor may see.
func (a Actor) ScopeJobs(db *gorm.DB) *gorm.DB {
	if a.IsAdmin {
		return db
	}
	return db.Where("transcription_jobs.user_id = ?", a.UserID)
}

// actorFromContext returns the actor set by the auth middleware without writing a response.
func actorFromContext(c *gin.Context) (Actor, bool) {
	raw, ok := c.Get("user_id")
	if !ok {
		return Actor{}, false
	}
	var id uint
	switch v := raw.(type) {
	case uint:
		id = v
	case int:
		id = uint(v)
	case float64:
		id = uint(v)
	default:
		return Actor{}, false
	}
	isAdmin, _ := c.Get("is_admin")
	admin, _ := isAdmin.(bool)
	return Actor{UserID: id, IsAdmin: admin}, true
}

// currentActor returns the actor set by the auth middleware. It writes a 401 and
// returns false when the request carries no user (should not happen behind the
// auth middleware).
func currentActor(c *gin.Context) (Actor, bool) {
	actor, ok := actorFromContext(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Missing authentication"})
		c.Abort()
		return Actor{}, false
	}
	return actor, true
}

// actorUserID returns the acting user's id, used to stamp the owner on new recordings.
func actorUserID(c *gin.Context) *uint {
	actor, ok := actorFromContext(c)
	if !ok {
		return nil
	}
	id := actor.UserID
	return &id
}

// canAccess reports whether the current actor may see the given recording. It writes
// nothing: callers answer with their own not-found response.
func canAccess(c *gin.Context, job *models.TranscriptionJob) bool {
	actor, ok := actorFromContext(c)
	return ok && actor.CanAccessJob(job)
}

// canAccessJobID is canAccess for handlers that only hold the recording id. Missing
// recordings report false, so callers can treat both cases as not found.
func (h *Handler) canAccessJobID(c *gin.Context, jobID string) bool {
	actor, ok := actorFromContext(c)
	if !ok || jobID == "" {
		return false
	}
	var count int64
	err := actor.ScopeJobs(h.jobRepo.DB().WithContext(c.Request.Context()).Model(&models.TranscriptionJob{})).
		Where("transcription_jobs.id = ?", jobID).
		Count(&count).Error
	return err == nil && count > 0
}

// requireAdmin is a middleware for routes that change instance-wide settings
// (LLM provider, queue, etc.). It must run after the auth middleware.
func requireAdmin() gin.HandlerFunc {
	return func(c *gin.Context) {
		actor, ok := currentActor(c)
		if !ok {
			return
		}
		if !actor.IsAdmin {
			c.JSON(http.StatusForbidden, gin.H{"error": "Admin only"})
			c.Abort()
			return
		}
		c.Next()
	}
}

// jobNotFound writes the uniform "not found" response used for both missing and
// not-permitted recordings.
func jobNotFound(c *gin.Context) {
	c.JSON(http.StatusNotFound, gin.H{"error": "Job not found"})
}

// jobListItem is a recording in an admin's list, with the owner's display name.
type jobListItem struct {
	models.TranscriptionJob
	OwnerName string `json:"owner_name,omitempty"`
}

// withOwnerNames adds each recording's owner name (display name, falling back to
// username) for the admin view of the recordings list.
func (h *Handler) withOwnerNames(c *gin.Context, jobs []models.TranscriptionJob) []jobListItem {
	var ids []uint
	seen := make(map[uint]bool)
	for _, job := range jobs {
		if job.UserID != nil && !seen[*job.UserID] {
			seen[*job.UserID] = true
			ids = append(ids, *job.UserID)
		}
	}

	names := make(map[uint]string)
	if len(ids) > 0 {
		var users []models.User
		err := h.userRepo.DB().WithContext(c.Request.Context()).
			Select("id", "username", "display_name").
			Where("id IN ?", ids).
			Find(&users).Error
		if err == nil {
			for _, u := range users {
				name := u.Username
				if u.DisplayName != nil && *u.DisplayName != "" {
					name = *u.DisplayName
				}
				names[u.ID] = name
			}
		}
	}

	items := make([]jobListItem, len(jobs))
	for i, job := range jobs {
		items[i] = jobListItem{TranscriptionJob: job}
		if job.UserID != nil {
			items[i].OwnerName = names[*job.UserID]
		}
	}
	return items
}

// CurrentUserResponse is the signed-in user as returned by GET /api/v1/auth/me.
type CurrentUserResponse struct {
	ID          uint   `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	IsAdmin     bool   `json:"is_admin"`
}

// GetCurrentUser returns the acting user (JWT or API key owner)
// @Summary Get current user
// @Description Get the signed-in user, including whether they are an admin
// @Tags auth
// @Produce json
// @Success 200 {object} CurrentUserResponse
// @Failure 401 {object} map[string]string
// @Security ApiKeyAuth
// @Security BearerAuth
// @Router /api/v1/auth/me [get]
func (h *Handler) GetCurrentUser(c *gin.Context) {
	actor, ok := currentActor(c)
	if !ok {
		return
	}
	user, err := h.userRepo.FindByID(c.Request.Context(), actor.UserID)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not found"})
		return
	}
	resp := CurrentUserResponse{ID: user.ID, Username: user.Username, IsAdmin: user.IsAdmin}
	if user.DisplayName != nil {
		resp.DisplayName = *user.DisplayName
	}
	c.JSON(http.StatusOK, resp)
}
