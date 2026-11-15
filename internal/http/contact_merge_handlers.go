package http

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/i18n"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// handleMergeContacts links selected contacts to a tenant_user identity.
// POST /v1/contacts/merge
func (h *ChannelInstancesHandler) handleMergeContacts(w http.ResponseWriter, r *http.Request) {
	locale := store.LocaleFromContext(r.Context())
	tid := store.TenantIDFromContext(r.Context())
	if tid == uuid.Nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": i18n.T(locale, i18n.MsgTenantScopeRequired)})
		return
	}

	var body struct {
		ContactIDs   []uuid.UUID `json:"contact_ids"`
		TenantUserID *uuid.UUID  `json:"tenant_user_id"`
		CreateUser   *struct {
			UserID      string `json:"user_id"`
			DisplayName string `json:"display_name"`
		} `json:"create_user"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": i18n.T(locale, i18n.MsgInvalidJSON)})
		return
	}

	if len(body.ContactIDs) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": i18n.T(locale, i18n.MsgContactIDsRequired)})
		return
	}
	if len(body.ContactIDs) > 500 {
		body.ContactIDs = body.ContactIDs[:500]
	}
	hasTU := body.TenantUserID != nil
	hasCU := body.CreateUser != nil
	if hasTU == hasCU { // must have exactly one
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": i18n.T(locale, i18n.MsgMergeTargetRequired)})
		return
	}

	var targetID uuid.UUID
	var targetUserID string // tenant_user.user_id string for context file migration

	if hasTU {
		// Link to existing tenant_user — verify same tenant.
		tu, err := h.tenantStore.GetTenantUser(r.Context(), *body.TenantUserID)
		if err != nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": i18n.T(locale, i18n.MsgTenantUserNotFound)})
			return
		}
		if tu.TenantID != tid {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": i18n.T(locale, i18n.MsgTenantMismatch)})
			return
		}
		targetID = tu.ID
		targetUserID = tu.UserID
	} else {
		// Create new tenant_user.
		userID := body.CreateUser.UserID
		displayName := body.CreateUser.DisplayName
		if userID == "" {
			// Fallback: derive from first contact's username.
			userID = h.deriveUserIDFromContacts(r.Context(), body.ContactIDs)
		}
		if userID == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": i18n.T(locale, i18n.MsgRequired, "user_id")})
			return
		}
		// A merged identity is a person reached through channels, not a
		// dashboard account: give it the lowest dashboard role. Company rank
		// lives in metadata.level, never in this role.
		tu, err := h.tenantStore.CreateTenantUserReturning(r.Context(), tid, userID, displayName, store.TenantRoleViewer)
		if err != nil {
			slog.Error("contacts.merge.create_user", "error", err)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": i18n.T(locale, i18n.MsgFailedToCreate, "tenant user", err.Error())})
			return
		}
		targetID = tu.ID
		targetUserID = tu.UserID
	}

	if err := h.contactStore.MergeContacts(r.Context(), body.ContactIDs, targetID); err != nil {
		slog.Error("contacts.merge", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": i18n.T(locale, i18n.MsgFailedToUpdate, "contacts", err.Error())})
		return
	}

	// Migrate user_context_files from old sender_ids to new tenant_user_id.
	h.migrateContextFilesOnMerge(r.Context(), body.ContactIDs, targetUserID)

	emitAudit(h.msgBus, r, "contacts.merged", "tenant_user", targetID.String())
	writeJSON(w, http.StatusOK, map[string]any{
		"merged_id":    targetID,
		"merged_count": len(body.ContactIDs),
	})
}

// handleUnmergeContacts removes merged_id from selected contacts.
// POST /v1/contacts/unmerge
func (h *ChannelInstancesHandler) handleUnmergeContacts(w http.ResponseWriter, r *http.Request) {
	locale := store.LocaleFromContext(r.Context())
	tid := store.TenantIDFromContext(r.Context())
	if tid == uuid.Nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": i18n.T(locale, i18n.MsgTenantScopeRequired)})
		return
	}

	var body struct {
		ContactIDs []uuid.UUID `json:"contact_ids"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": i18n.T(locale, i18n.MsgInvalidJSON)})
		return
	}
	if len(body.ContactIDs) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": i18n.T(locale, i18n.MsgContactIDsRequired)})
		return
	}
	if len(body.ContactIDs) > 500 {
		body.ContactIDs = body.ContactIDs[:500]
	}

	if err := h.contactStore.UnmergeContacts(r.Context(), body.ContactIDs); err != nil {
		slog.Error("contacts.unmerge", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": i18n.T(locale, i18n.MsgFailedToUpdate, "contacts", err.Error())})
		return
	}

	emitAudit(h.msgBus, r, "contacts.unmerged", "contacts", "")
	writeJSON(w, http.StatusOK, map[string]any{"unmerged_count": len(body.ContactIDs)})
}

// handleListMergedContacts returns contacts linked to a tenant_user.
// GET /v1/contacts/merged/{tenantUserId}
func (h *ChannelInstancesHandler) handleListMergedContacts(w http.ResponseWriter, r *http.Request) {
	locale := store.LocaleFromContext(r.Context())
	tid := store.TenantIDFromContext(r.Context())
	if tid == uuid.Nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": i18n.T(locale, i18n.MsgTenantScopeRequired)})
		return
	}

	mergedID, err := uuid.Parse(r.PathValue("tenantUserId"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": i18n.T(locale, i18n.MsgInvalidID, "tenantUserId")})
		return
	}

	contacts, err := h.contactStore.GetContactsByMergedID(r.Context(), mergedID)
	if err != nil {
		slog.Error("contacts.merged.list", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": i18n.T(locale, i18n.MsgFailedToList, "contacts")})
		return
	}
	if contacts == nil {
		contacts = []store.ChannelContact{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"contacts": contacts})
}

// handleListTenantUsers returns users for the current tenant (for merge dialog dropdown).
// GET /v1/tenant-users
func (h *ChannelInstancesHandler) handleListTenantUsers(w http.ResponseWriter, r *http.Request) {
	locale := store.LocaleFromContext(r.Context())
	tid := store.TenantIDFromContext(r.Context())
	if tid == uuid.Nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": i18n.T(locale, i18n.MsgTenantScopeRequired)})
		return
	}

	users, err := h.tenantStore.ListUsers(r.Context(), tid)
	if err != nil {
		slog.Error("tenant_users.list", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": i18n.T(locale, i18n.MsgFailedToList, "tenant users")})
		return
	}
	if users == nil {
		users = []store.TenantUserData{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": users})
}

// handleUpdateTenantUserProfile edits the person record behind merged
// contacts: display name plus the title / department / level attributes that
// the agent sees as the verified person of a sender.
// PATCH /v1/tenant-users/{id}
func (h *ChannelInstancesHandler) handleUpdateTenantUserProfile(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	locale := store.LocaleFromContext(ctx)
	if !requireTenantAdmin(w, r, h.tenantStore) {
		return
	}
	tid := store.TenantIDFromContext(ctx)
	if tid == uuid.Nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": i18n.T(locale, i18n.MsgTenantScopeRequired)})
		return
	}
	profileStore, ok := h.tenantStore.(store.TenantUserProfileStore)
	if !ok {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "tenant user profile editing not available"})
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": i18n.T(locale, i18n.MsgInvalidRequest, "id")})
		return
	}

	// Pointer fields: absent = leave unchanged, "" = clear.
	var body struct {
		DisplayName *string `json:"display_name"`
		Title       *string `json:"title"`
		Department  *string `json:"department"`
		Level       *string `json:"level"`
		// External is the group of somebody outside the organisation;
		// "" makes them an internal person again.
		External *string `json:"external"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": i18n.T(locale, i18n.MsgInvalidJSON)})
		return
	}

	attrs := map[string]string{}
	for key, v := range map[string]*string{
		store.PersonMetaTitle:      body.Title,
		store.PersonMetaDepartment: body.Department,
		store.PersonMetaLevel:      body.Level,
		store.PersonMetaExternal:   body.External,
	} {
		if v == nil {
			continue
		}
		val := strings.TrimSpace(*v)
		if len([]rune(val)) > maxPersonAttributeRunes {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": i18n.T(locale, i18n.MsgInvalidRequest, key)})
			return
		}
		attrs[key] = val
	}
	if lvl, set := attrs[store.PersonMetaLevel]; set && !store.ValidPersonLevel(lvl) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": i18n.T(locale, i18n.MsgInvalidRequest, "level")})
		return
	}
	if ext, set := attrs[store.PersonMetaExternal]; set && !store.ValidExternalGroup(ext) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": i18n.T(locale, i18n.MsgInvalidRequest, "external")})
		return
	}
	var displayName *string
	if body.DisplayName != nil {
		name := strings.TrimSpace(*body.DisplayName)
		if name == "" || len([]rune(name)) > maxPersonAttributeRunes {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": i18n.T(locale, i18n.MsgInvalidRequest, "display_name")})
			return
		}
		displayName = &name
	}

	current, err := h.tenantStore.GetTenantUser(ctx, id)
	if err != nil || current.TenantID != tid {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": i18n.T(locale, i18n.MsgTenantUserNotFound)})
		return
	}
	metadata, err := store.MergePersonAttributes(current.Metadata, attrs)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": i18n.T(locale, i18n.MsgFailedToUpdate, "tenant user", err.Error())})
		return
	}

	updated, err := profileStore.SetTenantUserProfile(ctx, tid, id, displayName, metadata)
	if errors.Is(err, sql.ErrNoRows) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": i18n.T(locale, i18n.MsgTenantUserNotFound)})
		return
	}
	if err != nil {
		slog.Error("tenant_users.update_profile", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": i18n.T(locale, i18n.MsgFailedToUpdate, "tenant user", err.Error())})
		return
	}

	// The sender→person lookup is cached; drop it so the next message sees the edit.
	if inv, ok := h.contactStore.(interface{ InvalidateContactResolveCache() }); ok {
		inv.InvalidateContactResolveCache()
	}

	emitAudit(h.msgBus, r, "tenant_user.profile_updated", "tenant_user", id.String())
	writeJSON(w, http.StatusOK, updated)
}

// handleCreateTenantUser adds a person to the directory before any of their
// accounts has been seen, so a staff list can be loaded up front and contacts
// merged into it later. Idempotent on user_id: an existing person keeps their
// role and has the supplied fields applied.
// POST /v1/tenant-users
func (h *ChannelInstancesHandler) handleCreateTenantUser(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	locale := store.LocaleFromContext(ctx)
	if !requireTenantAdmin(w, r, h.tenantStore) {
		return
	}
	tid := store.TenantIDFromContext(ctx)
	if tid == uuid.Nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": i18n.T(locale, i18n.MsgTenantScopeRequired)})
		return
	}
	profileStore, ok := h.tenantStore.(store.TenantUserProfileStore)
	if !ok {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "tenant user profile editing not available"})
		return
	}

	var body struct {
		UserID      string `json:"user_id"`
		DisplayName string `json:"display_name"`
		Title       string `json:"title"`
		Department  string `json:"department"`
		Level       string `json:"level"`
		External    string `json:"external"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": i18n.T(locale, i18n.MsgInvalidJSON)})
		return
	}
	userID := strings.TrimSpace(body.UserID)
	if userID == "" || len([]rune(userID)) > maxPersonAttributeRunes || strings.ContainsAny(userID, " \t\r\n") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": i18n.T(locale, i18n.MsgInvalidRequest, "user_id")})
		return
	}
	attrs := map[string]string{
		store.PersonMetaTitle:      strings.TrimSpace(body.Title),
		store.PersonMetaDepartment: strings.TrimSpace(body.Department),
		store.PersonMetaLevel:      strings.TrimSpace(body.Level),
		store.PersonMetaExternal:   strings.TrimSpace(body.External),
	}
	displayName := strings.TrimSpace(body.DisplayName)
	for key, val := range map[string]string{
		"display_name":             displayName,
		store.PersonMetaTitle:      attrs[store.PersonMetaTitle],
		store.PersonMetaDepartment: attrs[store.PersonMetaDepartment],
	} {
		if len([]rune(val)) > maxPersonAttributeRunes {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": i18n.T(locale, i18n.MsgInvalidRequest, key)})
			return
		}
	}
	if !store.ValidPersonLevel(attrs[store.PersonMetaLevel]) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": i18n.T(locale, i18n.MsgInvalidRequest, "level")})
		return
	}
	if !store.ValidExternalGroup(attrs[store.PersonMetaExternal]) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": i18n.T(locale, i18n.MsgInvalidRequest, "external")})
		return
	}
	// Only apply attributes the caller actually sent, so re-posting a person
	// with fewer fields does not wipe the others.
	for key, val := range attrs {
		if val == "" {
			delete(attrs, key)
		}
	}

	// People in the directory are not dashboard accounts: lowest dashboard
	// role. Company rank is the level attribute, not this role.
	tu, err := h.tenantStore.CreateTenantUserReturning(ctx, tid, userID, displayName, store.TenantRoleViewer)
	if err != nil {
		slog.Error("tenant_users.create", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": i18n.T(locale, i18n.MsgFailedToCreate, "tenant user", err.Error())})
		return
	}
	if len(attrs) > 0 {
		metadata, err := store.MergePersonAttributes(tu.Metadata, attrs)
		if err == nil {
			tu, err = profileStore.SetTenantUserProfile(ctx, tid, tu.ID, nil, metadata)
		}
		if err != nil {
			slog.Error("tenant_users.create.attributes", "error", err)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": i18n.T(locale, i18n.MsgFailedToUpdate, "tenant user", err.Error())})
			return
		}
		if inv, ok := h.contactStore.(interface{ InvalidateContactResolveCache() }); ok {
			inv.InvalidateContactResolveCache()
		}
	}

	emitAudit(h.msgBus, r, "tenant_user.created", "tenant_user", tu.ID.String())
	writeJSON(w, http.StatusOK, tu)
}

// maxPersonAttributeRunes bounds each person field; the prompt line truncates
// values at 100 runes anyway.
const maxPersonAttributeRunes = 100

// migrateContextFilesOnMerge moves user_context_files from old sender_ids to the new tenant_user_id.
// Best-effort: log errors but don't fail the merge.
func (h *ChannelInstancesHandler) migrateContextFilesOnMerge(ctx context.Context, contactIDs []uuid.UUID, newUserID string) {
	// Batch-fetch sender_ids from merged contacts in one query.
	oldUserIDs, err := h.contactStore.GetSenderIDsByContactIDs(ctx, contactIDs)
	if err != nil {
		slog.Warn("contacts.merge.get_sender_ids", "error", err)
		return
	}
	// Filter out the target user_id itself (no self-migration needed).
	filtered := oldUserIDs[:0]
	for _, id := range oldUserIDs {
		if id != newUserID {
			filtered = append(filtered, id)
		}
	}
	if len(filtered) == 0 {
		return
	}
	if err := h.agentStore.MigrateUserDataOnMerge(ctx, filtered, newUserID); err != nil {
		slog.Warn("contacts.merge.migrate_context_files", "error", err, "old_ids", filtered, "new_id", newUserID)
	}
}

// deriveUserIDFromContacts returns the first contact's username or sender_id as fallback user_id.
func (h *ChannelInstancesHandler) deriveUserIDFromContacts(ctx context.Context, contactIDs []uuid.UUID) string {
	if len(contactIDs) == 0 {
		return ""
	}
	c, err := h.contactStore.GetContactByID(ctx, contactIDs[0])
	if err != nil {
		return ""
	}
	if c.Username != nil && *c.Username != "" {
		return *c.Username
	}
	return c.SenderID
}
