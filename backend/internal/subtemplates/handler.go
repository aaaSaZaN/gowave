package subtemplates

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"gorm.io/gorm"

	"gowave/internal/database"
	"gowave/internal/httpx"
	"gowave/internal/notify"
)

type Handler struct {
	db *gorm.DB
}

func NewHandler(db *gorm.DB) *Handler {
	return &Handler{db: db}
}

func formatTemplateResponse(t *database.SubscriptionTemplate) map[string]interface{} {
	tags := []string(t.Tags)
	if tags == nil {
		tags = []string{}
	}

	var tJson json.RawMessage
	if t.TemplateJson != "" && t.TemplateJson != "null" {
		tJson = json.RawMessage(t.TemplateJson)
	}

	var yamlVal *string
	if t.TemplateYaml != "" {
		encoded := base64.StdEncoding.EncodeToString([]byte(t.TemplateYaml))
		yamlVal = &encoded
	}

	return map[string]interface{}{
		"uuid":                t.UUID,
		"viewPosition":        t.ViewPosition,
		"name":                t.Name,
		"tags":                tags,
		"templateType":        t.TemplateType,
		"templateJson":        tJson,
		"encodedTemplateYaml": yamlVal,
	}
}

func isUniqueConstraintError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return true
	}
	var pgErr interface{ SQLState() string }
	if errors.As(err, &pgErr) && pgErr.SQLState() == "23505" {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "UNIQUE constraint failed") || strings.Contains(msg, "duplicate key value violates unique constraint")
}

func (h *Handler) GetAllTemplates(w http.ResponseWriter, r *http.Request) {
	var templates []database.SubscriptionTemplate
	if err := h.db.Order("view_position asc, created_at asc").Find(&templates).Error; err != nil {
		httpx.Error(w, r, http.StatusInternalServerError, "A168", "Get all subscription templates error")
		return
	}
	if len(templates) == 0 {
		database.SeedDefaults(h.db)
		if err := h.db.Order("view_position asc, created_at asc").Find(&templates).Error; err != nil {
			httpx.Error(w, r, http.StatusInternalServerError, "A168", "Get all subscription templates error")
			return
		}
	}

	res := make([]map[string]interface{}, 0, len(templates))
	for _, t := range templates {
		res = append(res, formatTemplateResponse(&t))
	}

	httpx.Response(w, map[string]interface{}{
		"total":     len(res),
		"templates": res,
	})
}

func (h *Handler) GetTemplateByUuid(w http.ResponseWriter, r *http.Request) {
	uuidParam := chi.URLParam(r, "uuid")

	var t database.SubscriptionTemplate
	err := h.db.Where("uuid = ?", uuidParam).First(&t).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		httpx.Error(w, r, http.StatusNotFound, "A170", "Subscription template not found")
		return
	}
	if err != nil {
		httpx.Error(w, r, http.StatusInternalServerError, "A169", "Get subscription template by UUID error")
		return
	}

	httpx.Response(w, formatTemplateResponse(&t))
}

func (h *Handler) CreateTemplate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name         string `json:"name"`
		TemplateType string `json:"templateType"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "E000", "Invalid request body")
		return
	}

	var count int64
	h.db.Model(&database.SubscriptionTemplate{}).Count(&count)

	newUUID := uuid.New().String()
	now := time.Now().UTC()

	var defaultJson string
	var defaultYaml string

	switch body.TemplateType {
	case "XRAY_JSON":
		defaultJson = database.DefaultTemplateXrayJson
	case "SINGBOX":
		defaultJson = database.DefaultTemplateSingbox
	case "MIHOMO":
		defaultYaml = database.DefaultTemplateMihomo
	case "CLASH":
		defaultYaml = database.DefaultTemplateClash
	case "STASH":
		defaultYaml = database.DefaultTemplateStash
	default:
		defaultYaml = ""
	}

	t := database.SubscriptionTemplate{
		UUID:         newUUID,
		ViewPosition: int(count) + 1,
		Name:         strings.TrimSpace(body.Name),
		Tags:         database.StringArray{},
		TemplateType: body.TemplateType,
		TemplateYaml: defaultYaml,
		TemplateJson: defaultJson,
		CreatedAt:    now,
		UpdatedAt:    now,
	}

	if err := h.db.Create(&t).Error; err != nil {
		if isUniqueConstraintError(err) {
			httpx.Error(w, r, http.StatusBadRequest, "A176", "Template name already exists for this type")
			return
		}
		httpx.Error(w, r, http.StatusInternalServerError, "A179", "Create subscription template error")
		return
	}

	httpx.JSON(w, http.StatusCreated, map[string]interface{}{
		"response": formatTemplateResponse(&t),
	})
}

func (h *Handler) UpdateTemplate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		UUID                string          `json:"uuid"`
		Name                *string         `json:"name"`
		TemplateJson        json.RawMessage `json:"templateJson"`
		EncodedTemplateYaml *string         `json:"encodedTemplateYaml"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "E000", "Invalid request body")
		return
	}

	var t database.SubscriptionTemplate
	err := h.db.Where("uuid = ?", body.UUID).First(&t).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		httpx.Error(w, r, http.StatusNotFound, "A170", "Subscription template not found")
		return
	}
	if err != nil {
		httpx.Error(w, r, http.StatusInternalServerError, "A171", "Update subscription template error")
		return
	}

	updates := map[string]interface{}{
		"updated_at": time.Now().UTC(),
	}
	if body.Name != nil {
		updates["name"] = strings.TrimSpace(*body.Name)
	}
	if len(body.TemplateJson) > 0 && string(body.TemplateJson) != "null" {
		updates["template_json"] = string(body.TemplateJson)
	}
	if body.EncodedTemplateYaml != nil {
		decoded, err := base64.StdEncoding.DecodeString(*body.EncodedTemplateYaml)
		if err == nil {
			updates["template_yaml"] = string(decoded)
		} else {
			updates["template_yaml"] = *body.EncodedTemplateYaml
		}
	}

	result := h.db.Model(&t).Updates(updates)
	if result.Error != nil {
		if isUniqueConstraintError(result.Error) {
			httpx.Error(w, r, http.StatusBadRequest, "A176", "Template name already exists for this type")
			return
		}
		httpx.Error(w, r, http.StatusInternalServerError, "A171", "Update subscription template error")
		return
	}
	if result.RowsAffected == 0 {
		httpx.Error(w, r, http.StatusNotFound, "A170", "Subscription template not found")
		return
	}

	httpx.Response(w, formatTemplateResponse(&t))
}

func (h *Handler) DeleteTemplate(w http.ResponseWriter, r *http.Request) {
	uuidParam := chi.URLParam(r, "uuid")
	err := h.db.Transaction(func(tx *gorm.DB) error {
		// Clear referencing hosts and squad-template links explicitly so deletion
		// works even on schemas created without ON DELETE SET NULL on the FK.
		if err := tx.Model(&database.Host{}).Where("xray_json_template_uuid = ?", uuidParam).Update("xray_json_template_uuid", nil).Error; err != nil {
			return err
		}
		if err := tx.Where("template_uuid = ?", uuidParam).Delete(&database.ExternalSquadTemplate{}).Error; err != nil {
			return err
		}
		result := tx.Where("uuid = ?", uuidParam).Delete(&database.SubscriptionTemplate{})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		return nil
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		httpx.Error(w, r, http.StatusNotFound, "A170", "Subscription template not found")
		return
	}
	if err != nil {
		httpx.Error(w, r, http.StatusInternalServerError, "A177", "Delete subscription template error")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) ReorderTemplates(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Items []struct {
			UUID         string `json:"uuid"`
			ViewPosition int    `json:"viewPosition"`
		} `json:"items"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "E000", "Invalid request body")
		return
	}

	if err := h.db.Transaction(func(tx *gorm.DB) error {
		for _, item := range body.Items {
			if err := tx.Model(&database.SubscriptionTemplate{}).Where("uuid = ?", item.UUID).Update("view_position", item.ViewPosition).Error; err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		httpx.Error(w, r, http.StatusInternalServerError, "A171", "Update subscription template error")
		return
	}

	var templates []database.SubscriptionTemplate
	if err := h.db.Order("view_position asc, created_at asc").Find(&templates).Error; err != nil {
		httpx.Error(w, r, http.StatusInternalServerError, "A168", "Get all subscription templates error")
		return
	}
	res := make([]map[string]interface{}, 0, len(templates))
	for _, t := range templates {
		res = append(res, formatTemplateResponse(&t))
	}

	httpx.Response(w, map[string]interface{}{
		"total":     len(res),
		"templates": res,
	})
}

func (h *Handler) GetTemplateTags(w http.ResponseWriter, r *http.Request) {
	var templates []database.SubscriptionTemplate
	if err := h.db.Find(&templates).Error; err != nil {
		httpx.Error(w, r, http.StatusInternalServerError, "A168", "Get all subscription templates error")
		return
	}

	tagMap := make(map[string]bool)
	for _, t := range templates {
		for _, tag := range t.Tags {
			tagMap[tag] = true
		}
	}

	tagList := make([]string, 0, len(tagMap))
	for tag := range tagMap {
		tagList = append(tagList, tag)
	}

	httpx.Response(w, map[string]interface{}{
		"tags": tagList,
	})
}

func (h *Handler) SetTemplateTags(w http.ResponseWriter, r *http.Request) {
	var body struct {
		UUID string   `json:"uuid"`
		Tags []string `json:"tags"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "E000", "Invalid request body")
		return
	}
	tags := body.Tags
	if tags == nil {
		tags = []string{}
	}

	result := h.db.Model(&database.SubscriptionTemplate{}).Where("uuid = ?", body.UUID).Update("tags", database.StringArray(tags))
	if result.Error != nil {
		httpx.Error(w, r, http.StatusInternalServerError, "A171", "Update subscription template error")
		return
	}
	if result.RowsAffected == 0 {
		httpx.Error(w, r, http.StatusNotFound, "A170", "Subscription template not found")
		return
	}

	httpx.Response(w, map[string]interface{}{
		"uuid": body.UUID,
		"tags": tags,
	})
}

func formatSubpageConfigResponse(c *database.SubscriptionPageConfig) map[string]interface{} {
	tags := []string(c.Tags)
	if tags == nil {
		tags = []string{}
	}

	cfg := json.RawMessage("{}")
	if c.Config != "" && c.Config != "null" {
		cfg = json.RawMessage(c.Config)
	}

	return map[string]interface{}{
		"uuid":         c.UUID,
		"viewPosition": c.ViewPosition,
		"name":         c.Name,
		"tags":         tags,
		"config":       cfg,
	}
}

func (h *Handler) GetAllConfigs(w http.ResponseWriter, r *http.Request) {
	var configs []database.SubscriptionPageConfig
	if err := h.db.Order("view_position asc, created_at asc").Find(&configs).Error; err != nil {
		httpx.Error(w, r, http.StatusInternalServerError, "A208", "Get all subscription page configs error")
		return
	}
	if len(configs) == 0 {
		database.SeedDefaults(h.db)
		if err := h.db.Order("view_position asc, created_at asc").Find(&configs).Error; err != nil {
			httpx.Error(w, r, http.StatusInternalServerError, "A208", "Get all subscription page configs error")
			return
		}
	}

	res := make([]map[string]interface{}, 0, len(configs))
	for _, c := range configs {
		res = append(res, formatSubpageConfigResponse(&c))
	}

	httpx.Response(w, map[string]interface{}{
		"total":   len(res),
		"configs": res,
	})
}

func (h *Handler) GetConfigByUuid(w http.ResponseWriter, r *http.Request) {
	uuidParam := chi.URLParam(r, "uuid")

	var c database.SubscriptionPageConfig
	err := h.db.Where("uuid = ?", uuidParam).First(&c).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		httpx.Error(w, r, http.StatusNotFound, "A206", "Subscription page config not found")
		return
	}
	if err != nil {
		httpx.Error(w, r, http.StatusInternalServerError, "A207", "Get subscription page config by UUID error")
		return
	}

	httpx.Response(w, formatSubpageConfigResponse(&c))
}

func (h *Handler) CreateConfig(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "E000", "Invalid request body")
		return
	}

	var count int64
	h.db.Model(&database.SubscriptionPageConfig{}).Count(&count)

	newUUID := uuid.New().String()
	now := time.Now().UTC()

	c := database.SubscriptionPageConfig{
		UUID:         newUUID,
		ViewPosition: int(count) + 1,
		Name:         strings.TrimSpace(body.Name),
		Tags:         database.StringArray{},
		Config:       database.DefaultSubpageConfigData,
		CreatedAt:    now,
		UpdatedAt:    now,
	}

	if err := h.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&c).Error; err != nil {
			return err
		}
		return subpageChanged(tx, "CREATED", c.UUID)
	}); err != nil {
		if isUniqueConstraintError(err) {
			httpx.Error(w, r, http.StatusBadRequest, "A210", "Config name already exists")
			return
		}
		httpx.Error(w, r, http.StatusInternalServerError, "A214", "Create subscription page config error")
		return
	}

	httpx.JSON(w, http.StatusCreated, map[string]interface{}{
		"response": formatSubpageConfigResponse(&c),
	})
}

func (h *Handler) UpdateConfig(w http.ResponseWriter, r *http.Request) {
	var body struct {
		UUID   string          `json:"uuid"`
		Name   *string         `json:"name"`
		Config json.RawMessage `json:"config"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "E000", "Invalid request body")
		return
	}

	var c database.SubscriptionPageConfig
	err := h.db.Where("uuid = ?", body.UUID).First(&c).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		httpx.Error(w, r, http.StatusNotFound, "A206", "Subscription page config not found")
		return
	}
	if err != nil {
		httpx.Error(w, r, http.StatusInternalServerError, "A211", "Update subscription page config error")
		return
	}

	if body.Name != nil {
		c.Name = strings.TrimSpace(*body.Name)
	}
	if len(body.Config) > 0 && string(body.Config) != "null" {
		c.Config = string(body.Config)
	}
	c.UpdatedAt = time.Now().UTC()

	if err := h.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(&c).Error; err != nil {
			return err
		}
		return subpageChanged(tx, "UPDATED", c.UUID)
	}); err != nil {
		if isUniqueConstraintError(err) {
			httpx.Error(w, r, http.StatusBadRequest, "A210", "Config name already exists")
			return
		}
		httpx.Error(w, r, http.StatusInternalServerError, "A211", "Update subscription page config error")
		return
	}

	httpx.Response(w, formatSubpageConfigResponse(&c))
}

// subpageChanged emits service.subpage_config_changed like upstream.
func subpageChanged(tx *gorm.DB, action, uuid string) error {
	return notify.Emit(tx, notify.Event{Name: "service.subpage_config_changed", Data: map[string]interface{}{
		"subpageConfig": map[string]string{"action": action, "uuid": uuid},
	}})
}

const defaultSubpageConfigUUID = "00000000-0000-0000-0000-000000000000"

func (h *Handler) DeleteConfig(w http.ResponseWriter, r *http.Request) {
	uuidParam := chi.URLParam(r, "uuid")
	if uuidParam == defaultSubpageConfigUUID {
		httpx.Error(w, r, http.StatusBadRequest, "A212", "Reserved subscription page config can't be deleted")
		return
	}
	err := h.db.Transaction(func(tx *gorm.DB) error {
		// Unlink external squads explicitly so deletion succeeds even on schemas
		// created before ON DELETE SET NULL was present on the FK constraint.
		if err := tx.Model(&database.ExternalSquad{}).Where("subpage_config_uuid = ?", uuidParam).Update("subpage_config_uuid", nil).Error; err != nil {
			return err
		}
		result := tx.Where("uuid = ?", uuidParam).Delete(&database.SubscriptionPageConfig{})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		return subpageChanged(tx, "DELETED", uuidParam)
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		httpx.Error(w, r, http.StatusNotFound, "A206", "Subscription page config not found")
		return
	}
	if err != nil {
		httpx.Error(w, r, http.StatusInternalServerError, "A213", "Delete subscription page config error")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func uniqueCloneName(tx *gorm.DB, base string) (string, error) {
	var existing []string
	prefix := base + " (Clone"
	if err := tx.Model(&database.SubscriptionPageConfig{}).Where("name LIKE ?", prefix+"%").Pluck("name", &existing).Error; err != nil {
		return "", err
	}
	taken := make(map[string]struct{}, len(existing))
	for _, n := range existing {
		taken[n] = struct{}{}
	}
	candidate := base + " (Clone)"
	if _, used := taken[candidate]; !used {
		return candidate, nil
	}
	for i := 2; ; i++ {
		candidate = fmt.Sprintf("%s (Clone %d)", base, i)
		if _, used := taken[candidate]; !used {
			return candidate, nil
		}
	}
}

func (h *Handler) CloneConfig(w http.ResponseWriter, r *http.Request) {
	var body struct {
		CloneFromUUID string `json:"cloneFromUuid"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "E000", "Invalid request body")
		return
	}

	var orig database.SubscriptionPageConfig
	err := h.db.Where("uuid = ?", body.CloneFromUUID).First(&orig).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		httpx.Error(w, r, http.StatusNotFound, "A206", "Subscription page config not found")
		return
	}
	if err != nil {
		httpx.Error(w, r, http.StatusInternalServerError, "A214", "Create subscription page config error")
		return
	}

	var clone database.SubscriptionPageConfig
	for attempt := range 5 {
		now := time.Now().UTC()
		err = h.db.Transaction(func(tx *gorm.DB) error {
			var count int64
			if err := tx.Model(&database.SubscriptionPageConfig{}).Count(&count).Error; err != nil {
				return err
			}
			name, err := uniqueCloneName(tx, orig.Name)
			if err != nil {
				return err
			}
			clone = database.SubscriptionPageConfig{
				UUID:         uuid.New().String(),
				ViewPosition: int(count) + 1,
				Name:         name,
				Tags:         orig.Tags,
				Config:       orig.Config,
				CreatedAt:    now,
				UpdatedAt:    now,
			}
			if err := tx.Create(&clone).Error; err != nil {
				return err
			}
			return subpageChanged(tx, "CREATED", clone.UUID)
		})
		if err == nil || !isUniqueConstraintError(err) || attempt == 4 {
			break
		}
	}
	if err != nil {
		if isUniqueConstraintError(err) {
			httpx.Error(w, r, http.StatusBadRequest, "A210", "Config name already exists")
			return
		}
		httpx.Error(w, r, http.StatusInternalServerError, "A214", "Create subscription page config error")
		return
	}

	httpx.JSON(w, http.StatusCreated, map[string]interface{}{
		"response": formatSubpageConfigResponse(&clone),
	})
}

func (h *Handler) ReorderConfigs(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Items []struct {
			UUID         string `json:"uuid"`
			ViewPosition int    `json:"viewPosition"`
		} `json:"items"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "E000", "Invalid request body")
		return
	}

	if err := h.db.Transaction(func(tx *gorm.DB) error {
		for _, item := range body.Items {
			if err := tx.Model(&database.SubscriptionPageConfig{}).Where("uuid = ?", item.UUID).Update("view_position", item.ViewPosition).Error; err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		httpx.Error(w, r, http.StatusInternalServerError, "A211", "Update subscription page config error")
		return
	}

	var configs []database.SubscriptionPageConfig
	if err := h.db.Order("view_position asc, created_at asc").Find(&configs).Error; err != nil {
		httpx.Error(w, r, http.StatusInternalServerError, "A208", "Get all subscription page configs error")
		return
	}
	res := make([]map[string]interface{}, 0, len(configs))
	for _, c := range configs {
		res = append(res, formatSubpageConfigResponse(&c))
	}

	httpx.Response(w, map[string]interface{}{
		"total":   len(res),
		"configs": res,
	})
}

func (h *Handler) GetConfigTags(w http.ResponseWriter, r *http.Request) {
	var configs []database.SubscriptionPageConfig
	if err := h.db.Find(&configs).Error; err != nil {
		httpx.Error(w, r, http.StatusInternalServerError, "A208", "Get all subscription page configs error")
		return
	}

	tagMap := make(map[string]bool)
	for _, c := range configs {
		for _, tag := range c.Tags {
			tagMap[tag] = true
		}
	}

	tagList := make([]string, 0, len(tagMap))
	for tag := range tagMap {
		tagList = append(tagList, tag)
	}

	httpx.Response(w, map[string]interface{}{
		"tags": tagList,
	})
}

func (h *Handler) SetConfigTags(w http.ResponseWriter, r *http.Request) {
	var body struct {
		UUID string   `json:"uuid"`
		Tags []string `json:"tags"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "E000", "Invalid request body")
		return
	}
	tags := body.Tags
	if tags == nil {
		tags = []string{}
	}

	result := h.db.Model(&database.SubscriptionPageConfig{}).Where("uuid = ?", body.UUID).Update("tags", database.StringArray(tags))
	if result.Error != nil {
		httpx.Error(w, r, http.StatusInternalServerError, "A211", "Update subscription page config error")
		return
	}
	if result.RowsAffected == 0 {
		httpx.Error(w, r, http.StatusNotFound, "A206", "Subscription page config not found")
		return
	}

	httpx.Response(w, map[string]interface{}{
		"uuid": body.UUID,
		"tags": tags,
	})
}
