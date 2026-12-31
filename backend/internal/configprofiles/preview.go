package configprofiles

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"text/template"

	"gowave/internal/configrender"
	"gowave/internal/database"
	"gowave/internal/jobs"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type preview struct {
	UUID        string          `json:"uuid"`
	Token       string          `json:"token"`
	Operation   string          `json:"operation"`
	Destructive bool            `json:"destructive"`
	Profiles    []profileChange `json:"profiles"`
}

type profileChange struct {
	UUID     string          `json:"uuid"`
	Name     string          `json:"name"`
	Before   json.RawMessage `json:"before"`
	Config   json.RawMessage `json:"config"`
	Computed json.RawMessage `json:"computed"`
	Changed  bool            `json:"changed"`
	Nodes    []targetNode    `json:"nodes"`
	Removed  []string        `json:"removed"`
	Hosts    []string        `json:"hosts"`
	Squads   []string        `json:"squads"`
	expected string
}

type targetNode struct {
	UUID                    string  `json:"uuid"`
	Name                    string  `json:"name"`
	IsDisabled              bool    `json:"disabled"`
	ActiveConfigProfileUUID *string `json:"-"`
	Selected                bool    `gorm:"-" json:"selected"`
}

var validProfileName = regexp.MustCompile(`^[A-Za-z0-9_ -]{2,30}$`)

func (d draft) profiles(tx *gorm.DB) ([]database.ConfigProfile, error) {
	var profiles []database.ConfigProfile
	switch d.Kind {
	case "profile":
		if d.UUID == "" {
			if d.TemplateUUID == "" || !validProfileName.MatchString(d.Name) {
				return nil, errors.New("invalid profile name or missing template")
			}
			var count int64
			if err := tx.Model(&database.ConfigProfile{}).Where("name = ?", d.Name).Count(&count).Error; err != nil {
				return nil, err
			}
			if count != 0 {
				return nil, errors.New("profile name already exists")
			}
			profiles = []database.ConfigProfile{{Name: d.Name, Config: "{}"}}
		} else {
			var p database.ConfigProfile
			if err := tx.Where("uuid = ?", d.UUID).First(&p).Error; err != nil {
				return nil, err
			}
			if profileRevision(p) != d.Revision {
				return nil, stale
			}
			profiles = append(profiles, p)
		}
		if d.TemplateUUID == "" && d.VariablesUUID != "" {
			return nil, errors.New("variables require a template")
		}
		profiles[0].TemplateUUID = nullableString(d.TemplateUUID)
		profiles[0].VariablesUUID = nullableString(d.VariablesUUID)
	case "template", "variables":
		if d.Name == "" || len([]rune(d.Name)) > 64 {
			return nil, errors.New("name must be 1–64 characters")
		}
		if d.Kind == "template" {
			if _, err := configrender.ParseTemplate(d.Source); err != nil {
				return nil, err
			}
		} else {
			if _, err := configrender.Variables(d.Source); err != nil {
				return nil, err
			}
		}
		if d.UUID == "" {
			return nil, nil
		}
		var model any = &database.ConfigTemplate{}
		column := "template_uuid"
		if d.Kind == "variables" {
			model = &database.ConfigVariables{}
			column = "variables_uuid"
		}
		var count int64
		if err := tx.Model(model).Where("uuid = ? AND revision = ?", d.UUID, d.Revision).Count(&count).Error; err != nil {
			return nil, err
		}
		if count != 1 {
			return nil, stale
		}
		if err := tx.Where(column+" = ?", d.UUID).Order("uuid").Find(&profiles).Error; err != nil {
			return nil, err
		}
	default:
		return nil, errors.New("invalid change kind")
	}
	return profiles, nil
}

// The same snapshot builder runs on preview and inside the write transaction.
// The digest covers source versions, outputs, affected links and node assignments.
func (d draft) prepare(tx *gorm.DB) (*preview, error) {
	profiles, err := d.profiles(tx)
	if err != nil {
		return nil, err
	}
	plan := &preview{UUID: d.UUID, Profiles: []profileChange{}}
	digest := sha256.New()
	encoder := json.NewEncoder(digest)
	if err := encoder.Encode(d); err != nil {
		return nil, err
	}
	snippets, err := configrender.LoadSnippets(tx)
	if err != nil {
		return nil, err
	}
	owners := map[string]string{}
	var inbounds []database.ConfigProfileInbound
	if len(profiles) > 0 {
		if err := tx.Select("profile_uuid", "tag").Find(&inbounds).Error; err != nil {
			return nil, err
		}
		for _, ib := range inbounds {
			owners[ib.Tag] = ib.ProfileUUID
		}
	}
	templates := map[string]*template.Template{}
	variables := map[string]map[string]any{}
	selected := map[string]bool{}
	total := 0
	for _, p := range profiles {
		if err := tx.Statement.Context.Err(); err != nil {
			return nil, err
		}
		if err := encoder.Encode([]any{profileRevision(p), p.TemplateUUID, p.VariablesUUID}); err != nil {
			return nil, err
		}
		var obj map[string]any
		if p.TemplateUUID == nil {
			obj, err = configrender.Object(p.Config)
		} else {
			id := *p.TemplateUUID
			if templates[id] == nil {
				var record database.ConfigTemplate
				if err := tx.First(&record, "uuid = ?", id).Error; err != nil {
					return nil, err
				}
				encoder.Encode(record.Revision)
				if d.Kind == "template" {
					record.Source = d.Source
				}
				templates[id], err = configrender.ParseTemplate(record.Source)
				if err != nil {
					return nil, err
				}
			}
			vars := map[string]any{}
			if p.VariablesUUID != nil {
				ref := *p.VariablesUUID
				if variables[ref] == nil {
					var record database.ConfigVariables
					if err := tx.First(&record, "uuid = ?", ref).Error; err != nil {
						return nil, err
					}
					encoder.Encode(record.Revision)
					if d.Kind == "variables" {
						record.Variables = d.Source
					}
					variables[ref], err = configrender.Variables(record.Variables)
					if err != nil {
						return nil, err
					}
				}
				vars = variables[ref]
			}
			obj, err = configrender.Render(templates[id], vars)
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p.Name, err)
		}
		item, err := inspect(tx, p, obj, owners, snippets)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p.Name, err)
		}
		total += len(item.Before) + len(item.Config) + len(item.Computed)
		if total > 48<<20 {
			return nil, errors.New("combined preview exceeds 48 MiB")
		}
		// Only one start per node. A direct assignment takes precedence over
		// legacy links to inbounds belonging to another profile.
		if item.Changed {
			for i := range item.Nodes {
				node := &item.Nodes[i]
				if node.ActiveConfigProfileUUID != nil && *node.ActiveConfigProfileUUID != "" && *node.ActiveConfigProfileUUID != item.UUID {
					continue
				}
				if !selected[node.UUID] {
					node.Selected = true
					selected[node.UUID] = true
				}
			}
		}
		plan.Destructive = plan.Destructive || len(item.Removed) > 0
		plan.Profiles = append(plan.Profiles, item)
	}
	if err := encoder.Encode(plan); err != nil {
		return nil, err
	}
	plan.Token = fmt.Sprintf("%x", digest.Sum(nil))
	return plan, nil
}

func inspect(tx *gorm.DB, p database.ConfigProfile, obj map[string]any, owners map[string]string, snippets configrender.Snippets) (profileChange, error) {
	item := profileChange{UUID: p.UUID, Name: p.Name, Nodes: []targetNode{}, Removed: []string{}, Hosts: []string{}, Squads: []string{}}
	before, err := configrender.Object(p.Config)
	if err != nil {
		return item, err
	}
	item.Before, err = json.Marshal(before)
	if err != nil {
		return item, err
	}
	item.Config, err = json.Marshal(obj)
	if err != nil {
		return item, err
	}
	item.Changed = p.UUID == "" || !bytes.Equal(item.Before, item.Config)
	seen := map[string]bool{}
	if raw, exists := obj["inbounds"]; exists {
		entries, ok := raw.([]any)
		if !ok {
			return item, errors.New("inbounds must be an array")
		}
		for _, entry := range entries {
			ib, _ := entry.(map[string]any)
			tag, _ := ib["tag"].(string)
			protocol, _ := ib["protocol"].(string)
			if strings.TrimSpace(tag) == "" || len([]rune(tag)) > 64 || strings.TrimSpace(protocol) == "" {
				return item, errors.New("inbound needs a tag (1–64 characters) and protocol")
			}
			if seen[tag] || (owners[tag] != "" && owners[tag] != p.UUID) {
				return item, fmt.Errorf("duplicate inbound tag %q", tag)
			}
			seen[tag] = true
			owners[tag] = p.UUID
		}
	}
	for name := range snippets.Expand(obj) {
		if _, ok := snippets[name]; !ok && p.TemplateUUID != nil {
			return item, fmt.Errorf("missing snippet %q", name)
		}
	}
	item.Computed, err = json.Marshal(obj)
	if err != nil {
		return item, err
	}
	if len(item.Computed) > configrender.MaxOutput {
		return item, errors.New("expanded config exceeds 4 MiB")
	}
	item.expected = configrender.Fingerprint(p.UUID, obj)
	if p.UUID == "" {
		return item, nil
	}
	if err := database.ProfileNodes(tx, []string{p.UUID}).Select("uuid,name,is_disabled,active_config_profile_uuid").Order("uuid").Find(&item.Nodes).Error; err != nil {
		return item, err
	}
	if !item.Changed {
		return item, nil
	}
	var existing []database.ConfigProfileInbound
	if err := tx.Select("uuid,tag").Where("profile_uuid = ?", p.UUID).Order("tag").Find(&existing).Error; err != nil {
		return item, err
	}
	var removed []string
	for _, ib := range existing {
		if !seen[ib.Tag] {
			item.Removed = append(item.Removed, ib.Tag)
			removed = append(removed, ib.UUID)
		}
	}
	if len(removed) > 0 {
		if err := tx.Model(&database.Host{}).Where("config_profile_inbound_uuid IN ?", removed).Order("uuid").Pluck("remark", &item.Hosts).Error; err != nil {
			return item, err
		}
		links := tx.Model(&database.InternalSquadInbound{}).Select("internal_squad_uuid").Where("inbound_uuid IN ?", removed)
		if err := tx.Model(&database.InternalSquad{}).Where("uuid IN (?)", links).Order("uuid").Pluck("name", &item.Squads).Error; err != nil {
			return item, err
		}
	}
	return item, nil
}

func (plan *preview) persist(tx *gorm.DB, d draft) error {
	if d.Kind != "profile" {
		id, err := d.saveSource(tx)
		if err != nil {
			return err
		}
		plan.UUID = id
	}

	for i := range plan.Profiles {
		item := &plan.Profiles[i]
		if !item.Changed && d.Kind != "profile" {
			continue
		}
		values := map[string]any{}
		if d.Kind == "profile" {
			values["template_uuid"] = nullableString(d.TemplateUUID)
			values["variables_uuid"] = nullableString(d.VariablesUUID)
		}
		created := item.UUID == ""
		if created {
			profile, err := NewService(tx).CreateProfile(item.Name, item.Config)
			if err != nil {
				return err
			}
			plan.UUID = profile.UUID
			item.UUID = profile.UUID
		} else if item.Changed {
			sorted, err := SortXrayConfig(item.Config)
			if err != nil {
				return err
			}
			values["config"] = string(sorted)
			if err := syncInbounds(tx, item.UUID, sorted, false); err != nil {
				return err
			}
		}
		result := tx.Model(&database.ConfigProfile{}).Where("uuid = ?", item.UUID).Updates(values)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return stale
		}
		for _, node := range item.Nodes {
			if !node.Selected || node.IsDisabled {
				continue
			}
			if plan.Operation == "" {
				plan.Operation = uuid.NewString()
			}
			if err := jobs.Enqueue(tx, "node-start", "apply:"+plan.Operation, node.UUID, jobs.NextRevision(), map[string]string{"uuid": node.UUID, "expected": item.expected}); err != nil {
				return err
			}
		}
	}
	return nil
}
