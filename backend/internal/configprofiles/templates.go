package configprofiles

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"

	"gowave/internal/database"
	"gowave/internal/httpx"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

func (h *Handler) RegisterTemplates(r chi.Router) {
	r.Get("/api/profile-templates", h.catalog)
	for _, kind := range []string{"template", "variables"} {
		path := "/api/profile-templates"
		if kind == "variables" {
			path = "/api/profile-variables"
			r.Get(path, h.catalog)
		}
		r.Get(path+"/{uuid}", h.source(kind))
		r.Delete(path+"/{uuid}", h.source(kind))
		r.Post(path, h.change(kind, true))
		r.Patch(path, h.change(kind, true))
	}
	r.Post("/api/profile-templates/preview", h.change("", false))
	r.Post("/api/profile-templates/apply", h.change("", true))
	r.Get("/api/profile-templates/operations/{uuid}", h.operation)
}

type binding struct {
	UUID          string  `json:"uuid"`
	Name          string  `json:"name"`
	TemplateUUID  *string `json:"templateUuid"`
	VariablesUUID *string `json:"variablesUuid"`
	Revision      string  `json:"revision"`
}

func profileRevision(p database.ConfigProfile) string {
	return p.UpdatedAt.UTC().Format(time.RFC3339Nano)
}

func (h *Handler) catalog(w http.ResponseWriter, r *http.Request) {
	db := h.service.db.WithContext(r.Context())
	var templates, variables []database.ConfigSource
	var profiles []database.ConfigProfile
	list := func(model any, items *[]database.ConfigSource) error {
		return db.Model(model).Select("uuid", "name", "revision").Order("name").Find(items).Error
	}
	if err := list(&database.ConfigVariables{}, &variables); err != nil {
		httpx.Error(w, r, 500, httpx.CodeInternal, "Cannot load variables")
		return
	}
	if r.URL.Path == "/api/profile-variables" {
		httpx.Response(w, variables)
		return
	}
	if list(&database.ConfigTemplate{}, &templates) != nil ||
		db.Select("uuid", "name", "template_uuid", "variables_uuid", "updated_at").Order("name").Find(&profiles).Error != nil {
		httpx.Error(w, r, 500, httpx.CodeInternal, "Cannot load template catalog")
		return
	}
	links := make([]binding, 0, len(profiles))
	for _, p := range profiles {
		links = append(links, binding{p.UUID, p.Name, p.TemplateUUID, p.VariablesUUID, profileRevision(p)})
	}
	httpx.Response(w, map[string]any{"templates": templates, "variables": variables, "profiles": links})
}

func (h *Handler) source(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		db := h.service.db.WithContext(r.Context())
		var record any = &database.ConfigTemplate{}
		if kind == "variables" {
			record = &database.ConfigVariables{}
		}
		query := db.Where("uuid = ?", chi.URLParam(r, "uuid"))
		if r.Method == http.MethodDelete {
			res := query.Where("revision = ?", r.URL.Query().Get("revision")).Delete(record)
			if res.Error != nil || res.RowsAffected != 1 {
				httpx.Error(w, r, 409, "GW409", "Source changed or is still linked to profiles")
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if err := query.First(record).Error; err != nil {
			httpx.Error(w, r, 404, "GW404", "Source not found")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		httpx.Response(w, record)
	}
}

type draft struct {
	Kind          string `json:"kind"`
	UUID          string `json:"uuid"`
	Revision      string `json:"revision"`
	Name          string `json:"name"`
	Source        string `json:"source"`
	TemplateUUID  string `json:"templateUuid"`
	VariablesUUID string `json:"variablesUuid"`
}

var stale = errors.New("source or preview changed, reload and check again")

func (h *Handler) change(kind string, apply bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			draft
			Token          string `json:"token"`
			ConfirmRemoval bool   `json:"confirmRemoval"`
		}
		if httpx.Decode(r, 4<<20, &body) != nil {
			httpx.Error(w, r, 400, "GW400", "Invalid request")
			return
		}
		if kind != "" {
			body.Kind = kind
			if (r.Method == http.MethodPatch) != (body.UUID != "") {
				httpx.Error(w, r, 400, "GW400", "PATCH requires an existing source")
				return
			}
		}
		body.Name = strings.TrimSpace(body.Name)
		var plan *preview
		err := h.service.db.WithContext(r.Context()).Transaction(func(tx *gorm.DB) error {
			var err error
			plan, err = body.draft.prepare(tx)
			if err != nil || !apply {
				return err
			}
			if plan.Token != body.Token {
				return stale
			}
			if plan.Destructive && !body.ConfirmRemoval {
				return errors.New("confirm removal of inbound links")
			}
			return plan.persist(tx, body.draft)
		}, &sql.TxOptions{Isolation: sql.LevelSerializable, ReadOnly: !apply})
		if err != nil {
			if errors.Is(err, stale) {
				httpx.Error(w, r, 409, "GW409", err.Error())
				return
			}
			httpx.Error(w, r, 400, "GW400", err.Error())
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		httpx.Response(w, plan)
	}
}

func (d draft) saveSource(tx *gorm.DB) (string, error) {
	meta := database.ConfigSource{UUID: uuid.NewString(), Name: d.Name, Revision: uuid.NewString()}
	if d.UUID != "" {
		meta.UUID = d.UUID
	}
	var record any = &database.ConfigTemplate{ConfigSource: meta, Source: d.Source}
	field := "source"
	if d.Kind == "variables" {
		record = &database.ConfigVariables{ConfigSource: meta, Variables: d.Source}
		field = "variables"
	}
	if d.UUID == "" {
		return meta.UUID, tx.Create(record).Error
	}
	result := tx.Model(record).Where("uuid = ? AND revision = ?", d.UUID, d.Revision)
	result = result.Updates(map[string]any{"name": d.Name, "revision": meta.Revision, field: d.Source})
	if result.Error != nil {
		return "", result.Error
	}
	if result.RowsAffected != 1 {
		return "", stale
	}
	return d.UUID, nil
}

func (h *Handler) operation(w http.ResponseWriter, r *http.Request) {
	var tasks []struct {
		Target    string `json:"uuid"`
		State     string `json:"state"`
		LastError string `json:"error"`
	}
	id := chi.URLParam(r, "uuid")
	err := h.service.db.Model(&database.Job{}).Select("target,state,last_error").Where("kind = ? AND entity_id = ?", "node-start", "apply:"+id).Find(&tasks).Error
	if err != nil {
		httpx.Error(w, r, 500, httpx.CodeInternal, "Cannot read application status")
		return
	}
	httpx.Response(w, tasks)
}
