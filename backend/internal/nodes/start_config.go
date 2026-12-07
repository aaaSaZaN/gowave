package nodes

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"gorm.io/gorm"
	"gowave/internal/configrender"
	"gowave/internal/database"
)

// inboundHash matches @remnawave/hashed-set 0.0.4. Set membership is
// order-independent and JavaScript charCodeAt operates on UTF-16 code units.
type inboundHash struct {
	seen      map[string]struct{}
	high, low uint32
}

func (hash *inboundHash) add(id string) {
	if _, ok := hash.seen[id]; ok {
		return
	}
	hash.seen[id] = struct{}{}
	h, l := uint32(5381), uint32(5387)
	for _, c := range utf16.Encode([]rune(id)) {
		h = h*33 + uint32(c)
		l = l*65 + uint32(c)*37
	}
	hash.high ^= h
	hash.low ^= l
}

func (hash *inboundHash) sum() string {
	format := func(value uint32) string {
		raw := strconv.FormatInt(int64(int32(value)), 16)
		if len(raw) < 8 {
			raw = strings.Repeat("0", 8-len(raw)) + raw
		}
		return raw
	}
	return format(hash.high) + format(hash.low)
}

type inboundClient struct {
	ID       string  `json:"id"`
	Email    string  `json:"email"`
	Password *string `json:"password,omitempty"`
	Method   string  `json:"method,omitempty"`
	Auth     *string `json:"auth,omitempty"`
}

const startConfigUserBatch = 1000

// A profile snapshot belongs only to jobs that already hold their node leases
// when preparation starts. Later jobs must read a fresh snapshot because a
// user-sync job may have applied newer access changes to their nodes.
const profileStartWindow = 20 * time.Millisecond

type profileStartGroup struct {
	ready    chan struct{}
	tags     map[string]bool
	allTags  bool
	prepared *startProfile
	err      error
}

type startProfile struct {
	config map[string]interface{}
	users  map[int]preparedInbound
}

type preparedInbound struct {
	clients []inboundClient
	hash    string
}

func (s *Service) prepareStartProfile(ctx context.Context, profile string, tags []string, share bool) (*startProfile, error) {
	if !share || profile == "" {
		return readStartProfile(ctx, s.db, profile, len(tags) == 0, tagSet(tags))
	}
	group, leader := s.joinStartGroup(profile, tags)
	if leader {
		go s.prepareStartGroup(context.WithoutCancel(ctx), profile, group)
	}
	select {
	case <-group.ready:
		return group.prepared, group.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *Service) joinStartGroup(profile string, tags []string) (*profileStartGroup, bool) {
	s.startMu.Lock()
	defer s.startMu.Unlock()
	group := s.startGroups[profile]
	leader := group == nil
	if leader {
		group = &profileStartGroup{ready: make(chan struct{}), tags: make(map[string]bool)}
		if s.startGroups == nil {
			s.startGroups = make(map[string]*profileStartGroup)
		}
		s.startGroups[profile] = group
	}
	group.allTags = group.allTags || len(tags) == 0
	for _, tag := range tags {
		group.tags[tag] = true
	}
	return group, leader
}

func (s *Service) prepareStartGroup(ctx context.Context, profile string, group *profileStartGroup) {
	time.Sleep(profileStartWindow)
	s.startMu.Lock()
	delete(s.startGroups, profile)
	s.startMu.Unlock()

	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	group.prepared, group.err = readStartProfile(ctx, s.db, profile, group.allTags, group.tags)
	close(group.ready)
}

func tagSet(tags []string) map[string]bool {
	active := make(map[string]bool, len(tags))
	for _, tag := range tags {
		active[tag] = true
	}
	return active
}

func readStartProfile(ctx context.Context, db *gorm.DB, profile string, allTags bool, tags map[string]bool) (*startProfile, error) {
	prepared := &startProfile{config: map[string]interface{}{}, users: make(map[int]preparedInbound)}
	if profile == "" {
		return prepared, nil
	}
	opts := &sql.TxOptions{ReadOnly: true}
	if db.Dialector.Name() == "postgres" {
		opts.Isolation = sql.LevelRepeatableRead
	}
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var cp database.ConfigProfile
		if err := tx.Where("uuid = ?", profile).First(&cp).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		config, err := configrender.Expand(tx, cp.Config)
		if err != nil {
			return err
		}
		prepared.config = config
		inbounds, _ := config["inbounds"].([]interface{})
		for index, raw := range inbounds {
			inbound, ok := raw.(map[string]interface{})
			if !ok {
				continue
			}
			tag, _ := inbound["tag"].(string)
			protocol, _ := inbound["protocol"].(string)
			if isSystemOrUnsecureProtocol(protocol) || (!allTags && !tags[tag]) {
				continue
			}
			users, err := readInboundClients(tx, profile, tag, protocol, inbound)
			if err != nil {
				return err
			}
			prepared.users[index] = users
		}
		return nil
	}, opts)
	return prepared, err
}

func (p *startProfile) forNode(tags []string) (map[string]interface{}, map[string]interface{}, error) {
	config := maps.Clone(p.config)
	rawInbounds, hasInbounds := p.config["inbounds"].([]interface{})
	hashes := []map[string]interface{}{}
	var filtered []interface{}
	var indexes []int
	if hasInbounds {
		activeTags := tagSet(tags)
		filtered = make([]interface{}, 0, len(rawInbounds))
		indexes = make([]int, 0, len(rawInbounds))
		for i, raw := range rawInbounds {
			inbound, structured := raw.(map[string]interface{})
			tag, _ := inbound["tag"].(string)
			protocol, _ := inbound["protocol"].(string)
			if len(tags) == 0 || !structured || activeTags[tag] || isSystemOrUnsecureProtocol(protocol) {
				filtered = append(filtered, raw)
				indexes = append(indexes, i)
			}
		}
		config["inbounds"] = filtered
	}
	empty, err := json.Marshal(config)
	if err != nil {
		return nil, nil, err
	}
	for i, index := range indexes {
		users, hasUsers := p.users[index]
		if !hasUsers {
			continue
		}
		inbound := maps.Clone(filtered[i].(map[string]interface{}))
		settings, _ := inbound["settings"].(map[string]interface{})
		settings = maps.Clone(settings)
		if settings == nil {
			settings = make(map[string]interface{})
		}
		settings["clients"] = users.clients
		inbound["settings"] = settings
		filtered[i] = inbound
		tag, _ := inbound["tag"].(string)
		hashes = append(hashes, map[string]interface{}{"usersCount": len(users.clients), "hash": users.hash, "tag": tag})
	}
	digest := sha256.Sum256(empty)
	return config, map[string]interface{}{"emptyConfig": hex.EncodeToString(digest[:]), "inbounds": hashes}, nil
}

func readInboundClients(db *gorm.DB, profile, tag, protocol string, inbound map[string]interface{}) (preparedInbound, error) {
	settings, _ := inbound["settings"].(map[string]interface{})
	method, _ := settings["method"].(string)
	if method == "" {
		method = "chacha20-ietf-poly1305"
	}
	clients := []inboundClient{}
	hash := inboundHash{seen: make(map[string]struct{})}
	batchSize := startConfigUserBatch
	if db.Dialector.Name() == "postgres" {
		batchSize = 5000
	}
	var afterID uint64
	for {
		var records []database.User
		// Repeat m.user_id > afterID inside EXISTS so PostgreSQL starts the
		// squad-membership index scan at the current cursor instead of scanning
		// from 0 on every page (O(N^2) across 200k users).
		err := db.Model(&database.User{}).Where(`users.id > ? AND users.status = 'ACTIVE' AND EXISTS (
			SELECT 1 FROM internal_squad_members m
			JOIN internal_squad_inbounds si ON si.internal_squad_uuid = m.internal_squad_uuid
			JOIN config_profile_inbounds ib ON ib.uuid = si.inbound_uuid
			WHERE m.user_id = users.id AND m.user_id > ? AND ib.tag = ? AND ib.profile_uuid = ?
		)`, afterID, afterID, tag, profile).
			Select("id", "vless_uuid", "trojan_password", "ss_password").
			Order("users.id ASC").
			Limit(batchSize).
			Find(&records).Error
		if err != nil {
			return preparedInbound{clients: clients, hash: hash.sum()}, err
		}
		if len(records) == 0 {
			break
		}
		for i := range records {
			user := &records[i]
			client := inboundClient{ID: user.VlessUUID, Email: strconv.FormatUint(user.ID, 10)}
			hash.add(user.VlessUUID)
			switch protocol {
			case "trojan":
				password := user.TrojanPassword
				client.Password = &password
			case "shadowsocks":
				password := user.SsPassword
				if strings.HasPrefix(method, "2022-") {
					password = base64.StdEncoding.EncodeToString([]byte(password))
				} else {
					client.Method = method
				}
				client.Password = &password
			case "hysteria":
				auth := user.VlessUUID
				client.Auth = &auth
			}
			clients = append(clients, client)
		}
		afterID = records[len(records)-1].ID
		if len(records) < batchSize {
			break
		}
	}
	return preparedInbound{clients: clients, hash: hash.sum()}, nil
}
