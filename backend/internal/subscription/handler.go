package subscription

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"

	"gowave/internal/database"
	"gowave/internal/httpx"
	"gowave/internal/subtpl"
	"gowave/internal/subtpl/js"
	"gowave/internal/subtpl/ojson"
)

// Handler ports upstream's subscription module on top of internal/subtpl.
type Handler struct {
	db              *gorm.DB
	subPublicDomain string
	disableHistory  bool
	history         *historyWriter
	hwid            *hwidWriter
	cache           *subCache
	userCache       *UserLRUCache
}

func NewHandler(db *gorm.DB, subPublicDomain string, userCacheSize int, userCacheTTL time.Duration) *Handler {
	h := &Handler{
		db:              db,
		subPublicDomain: subPublicDomain,
		history:         newHistoryWriter(db),
		hwid:            &hwidWriter{db: db},
		cache:           &subCache{now: time.Now},
		userCache:       newUserLRUCache(userCacheSize, userCacheTTL),
	}
	h.registerCacheInvalidation()
	return h
}

func (h *Handler) findUserWithSquads(shortUUID string) (*database.User, []string, error) {
	if h.userCache != nil {
		if cached, ok := h.userCache.Get(shortUUID); ok {
			return cloneUser(cached.User), cloneSquads(cached.InternalSquads), nil
		}
	}
	if h.userCache == nil {
		user, err := h.findUser("short_uuid", shortUUID)
		if err != nil {
			return nil, nil, err
		}
		squads, err := h.userInternalSquads(user.ID)
		if err != nil {
			return nil, nil, err
		}
		return user, squads, nil
	}

	tok := h.userCache.BeginLoad()
	defer h.userCache.EndLoad()
	started := h.userCache.now()
	// A request must not block behind a load started before an invalidation or
	// old enough to outlive the TTL window. SetIfFresh still checks the resolved
	// user ID so unrelated concurrent invalidations do not drop cold cache fills.
	window := started.UnixNano() / int64(h.userCache.ttl)
	key := strconv.FormatUint(tok.purgeGen, 10) + ":" + strconv.FormatUint(tok.evictSeq, 10) + ":" + strconv.FormatInt(window, 10) + ":" + shortUUID
	val, err, _ := h.userCache.sf.Do(key, func() (interface{}, error) {
		if cached, ok := h.userCache.Get(shortUUID); ok {
			return cached, nil
		}
		user, err := h.findUser("short_uuid", shortUUID)
		if err != nil {
			return nil, err
		}
		squads, err := h.userInternalSquads(user.ID)
		if err != nil {
			return nil, err
		}
		data := &CachedUserData{
			User:           user,
			InternalSquads: squads,
			ExpiresAt:      started.Add(h.userCache.ttl),
		}
		h.userCache.SetIfFresh(shortUUID, data, tok)
		return data, nil
	})
	if err != nil {
		return nil, nil, err
	}
	data := val.(*CachedUserData)
	return cloneUser(data.User), cloneSquads(data.InternalSquads), nil
}

// StartRequestWriters moves best-effort subscription records to background writers.
func (h *Handler) StartRequestWriters(ctx context.Context) {
	h.hwid.start(ctx)
	go h.history.Run(ctx)
}

// WaitRequestWriters shares the shutdown deadline between both writers.
func (h *Handler) WaitRequestWriters(timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	h.history.Wait(timeout)
	h.hwid.wait(time.Until(deadline))
}

// SetDisableHistory follows SERVICE_DISABLE_SRH_RECORDS.
func (h *Handler) SetDisableHistory(disabled bool) {
	h.disableHistory = disabled
}

// GetSubscriptionInfo serves GetSubscriptionInfoByShortUuidCommand.
func (h *Handler) GetSubscriptionInfo(w http.ResponseWriter, r *http.Request) {
	user, squads, err := h.findUserWithSquads(chi.URLParam(r, "shortUuid"))
	if err != nil {
		httpx.Error(w, r, http.StatusNotFound, "A025", "User not found")
		return
	}
	info, err := h.subscriptionInfoWithSquads(user, squads, nil, false)
	if err != nil {
		httpx.Error(w, r, http.StatusInternalServerError, "A001", "Server error")
		return
	}
	httpx.Response(w, info)
}

// daysLeft is dayjs(expireAt).diff(dayjs(), 'day'): truncated toward zero.
func daysLeft(expireAt time.Time) float64 {
	return float64(int64(expireAt.Sub(subtpl.Now()) / (24 * time.Hour)))
}

func prettyBytes(value int64) string {
	return js.PrettyBytes(float64(value), false, 0)
}

// subscriptionInfo ports SubscriptionService.getSubscriptionInfo; settings
// may be preloaded by the caller.
func (h *Handler) subscriptionInfo(user *database.User, settings *subSettings, authenticated bool) (*ojson.Object, error) {
	squads, _ := h.userInternalSquads(user.ID)
	return h.subscriptionInfoWithSquads(user, squads, settings, authenticated)
}

func (h *Handler) subscriptionInfoWithSquads(user *database.User, squads []string, settings *subSettings, authenticated bool) (*ojson.Object, error) {
	if settings == nil {
		loaded, err := h.loadSettings()
		if err != nil {
			return nil, err
		}
		settings = loaded
	}
	var overrides *subtpl.HostOverrides
	if user.ExternalSquadUUID != nil {
		settings, overrides = h.applySquadOverrides(settings, user.ExternalSquadUUID)
	}
	tplUser := templateUser(user)
	links := []string{}
	if !settings.Hwid.Enabled || authenticated {
		hosts, err := h.hostsForSquads(squads, false, false)
		if err != nil {
			hosts = nil
		}
		links = h.subscriptionLinks(tplUser, settings, hosts, overrides)
	}
	return h.browserInfo(tplUser, links), nil
}

func (h *Handler) subscriptionLinks(user *subtpl.User, settings *subSettings, hosts []*subtpl.Host, overrides *subtpl.HostOverrides) []string {
	resolved := subtpl.ResolveProxyConfig(subtpl.ResolveOptions{
		Settings: settings.template(), Hosts: hosts, User: user, HostOverrides: overrides, SubPublicDomain: h.subPublicDomain,
	})
	return subtpl.LinkList(resolved, false)
}

func (h *Handler) browserInfo(tplUser *subtpl.User, links []string) *ojson.Object {
	return ojson.New(
		"isFound", true,
		"user", ojson.New(
			"shortUuid", tplUser.ShortUUID,
			"daysLeft", daysLeft(tplUser.ExpireAt),
			"trafficUsed", prettyBytes(tplUser.UsedTrafficBytes),
			"trafficLimit", prettyBytes(tplUser.TrafficLimitBytes),
			"lifetimeTrafficUsed", prettyBytes(tplUser.LifetimeUsedTrafficBytes),
			"lifetimeTrafficUsedBytes", formatInt(tplUser.LifetimeUsedTrafficBytes),
			"trafficLimitBytes", formatInt(tplUser.TrafficLimitBytes),
			"trafficUsedBytes", formatInt(tplUser.UsedTrafficBytes),
			"username", tplUser.Username,
			"expiresAt", js.ISOString(tplUser.ExpireAt),
			"isActive", tplUser.Status == "ACTIVE",
			"userStatus", tplUser.Status,
			"trafficLimitStrategy", tplUser.TrafficLimitStrategy,
		),
		"links", stringsToAny(links),
		"ssConfLinks", ojson.New(),
		"subscriptionUrl", "https://"+h.subPublicDomain+"/"+tplUser.ShortUUID,
	)
}

func stringsToAny(list []string) []any {
	out := make([]any, len(list))
	for i, value := range list {
		out[i] = value
	}
	return out
}
