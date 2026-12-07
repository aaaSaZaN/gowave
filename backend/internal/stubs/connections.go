package stubs

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"
	"gowave/internal/database"
	"gowave/internal/httpx"
	"gowave/internal/jobs"
	"gowave/internal/nodes"
)

const (
	connectionsByUser = "connections-by-user"
	connectionsByNode = "connections-by-node"
)

type connectionProgress struct {
	Total     int `json:"total"`
	Completed int `json:"completed"`
	Percent   int `json:"percent"`
}

type connectionJobResult struct {
	IsCompleted bool                `json:"isCompleted"`
	IsFailed    bool                `json:"isFailed"`
	Progress    *connectionProgress `json:"progress,omitempty"`
	Result      json.RawMessage     `json:"result"`
}

type connectionIP struct {
	IP       string `json:"ip"`
	LastSeen string `json:"lastSeen"`
}

type nodeConnectionUser struct {
	UserID int            `json:"userId"`
	IPs    []connectionIP `json:"ips"`
}

type userConnectionNode struct {
	NodeUUID    string         `json:"nodeUuid"`
	NodeName    string         `json:"nodeName"`
	CountryCode string         `json:"countryCode"`
	IPs         []connectionIP `json:"ips"`
}

func (s *StubHandler) RegisterConnectionJobs(queue *jobs.Queue) {
	queue.Register(connectionsByUser, func(ctx context.Context, job *database.Job) error {
		// Leave time to persist partial results before the queue's 90-second deadline.
		return s.runConnectionsByUser(ctx, job, 70*time.Second)
	})
	queue.Register(connectionsByNode, s.runConnectionsByNode)
}

func (s *StubHandler) ConnectionsByUser(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "userId")
	s.enqueueConnections(w, r, connectionsByUser, id, connectionsByUser+":"+id)
}

func (s *StubHandler) ConnectionsByNode(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "nodeUuid")
	s.enqueueConnections(w, r, connectionsByNode, id, connectionsByNode+":"+id)
}

func (s *StubHandler) enqueueConnections(w http.ResponseWriter, r *http.Request, kind, entity, target string) {
	revision := uint64(time.Now().UnixNano())
	if err := jobs.Enqueue(s.db.WithContext(r.Context()), kind, entity, target, revision, nil); err != nil {
		http.Error(w, "queue unavailable", http.StatusServiceUnavailable)
		return
	}
	httpx.Response(w, map[string]string{"jobId": jobs.ID(kind, entity, target, revision)})
}

func (s *StubHandler) ConnectionsByUserResult(w http.ResponseWriter, r *http.Request) {
	s.readConnections(w, r, connectionsByUser)
}

func (s *StubHandler) ConnectionsByNodeResult(w http.ResponseWriter, r *http.Request) {
	s.readConnections(w, r, connectionsByNode)
}

func (s *StubHandler) readConnections(w http.ResponseWriter, r *http.Request, kind string) {
	id := chi.URLParam(r, "jobId")
	var job database.Job
	err := s.db.WithContext(r.Context()).Where("id = ? AND kind = ?", id, kind).First(&job).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		// Legacy and expired result IDs use the established empty response.
		out := map[string]interface{}{"isCompleted": true, "isFailed": false}
		if kind == connectionsByUser {
			out["progress"] = connectionProgress{Total: 1, Completed: 1, Percent: 100}
			out["result"] = map[string]interface{}{"success": true, "userId": 0, "nodes": []userConnectionNode{}}
		} else {
			out["result"] = map[string]interface{}{"success": true, "nodeUuid": id, "users": []nodeConnectionUser{}}
		}
		httpx.Response(w, out)
		return
	}
	if err != nil {
		http.Error(w, "failed to load connection job", http.StatusInternalServerError)
		return
	}
	var out connectionJobResult
	if job.Result != "" && json.Unmarshal([]byte(job.Result), &out) != nil {
		http.Error(w, "invalid connection job result", http.StatusInternalServerError)
		return
	}
	out.IsCompleted = job.State == "completed" || job.State == "failed"
	out.IsFailed = out.IsFailed || job.State == "failed"
	if !out.IsCompleted {
		out.Result = nil
		out.IsFailed = false
		if kind == connectionsByUser && out.Progress == nil {
			out.Progress = &connectionProgress{}
		}
	}
	httpx.Response(w, out)
}

func connectionIPs(source []nodes.NodeUserIPInfo) []connectionIP {
	ips := make([]connectionIP, 0, len(source))
	for _, entry := range source {
		ips = append(ips, connectionIP{IP: entry.IP, LastSeen: formatLastSeen(entry.LastSeen)})
	}
	return ips
}

func (s *StubHandler) runConnectionsByUser(ctx context.Context, job *database.Job, pollTimeout time.Duration) error {
	var fleet []database.Node
	if err := s.db.WithContext(ctx).Where("is_connected = ? AND is_disabled = ?", true, false).Order("uuid").Find(&fleet).Error; err != nil {
		return err
	}
	userID, _ := strconv.Atoi(job.EntityID)
	result := []userConnectionNode{}
	progress := connectionProgress{Total: len(fleet)}
	if client := s.getNodeClient(); client != nil && len(fleet) > 0 {
		poll, cancel := context.WithTimeout(ctx, pollTimeout)
		defer cancel()
		for batch := range slices.Chunk(fleet, 8) {
			if poll.Err() != nil {
				break
			}
			var group sync.WaitGroup
			replies := make([]struct {
				ok    bool
				match *userConnectionNode
			}, len(batch))
			for i, node := range batch {
				group.Go(func() {
					users, err := client.GetUsersIPListContext(poll, &node)
					if err != nil {
						return
					}
					replies[i].ok = true
					for _, user := range users {
						if user.UserID == userID && len(user.IPs) > 0 {
							replies[i].match = &userConnectionNode{NodeUUID: node.UUID, NodeName: node.Name, CountryCode: node.CountryCode, IPs: connectionIPs(user.IPs)}
							return
						}
					}
				})
			}
			group.Wait()
			for _, reply := range replies {
				if reply.ok {
					progress.Completed++
				}
				if reply.match != nil {
					result = append(result, *reply.match)
				}
			}
			progress.Percent = 100 * progress.Completed / progress.Total
			if err := jobs.SaveResult(s.db.WithContext(ctx), job, connectionJobResult{Progress: &progress}); err != nil {
				return err
			}
		}
	} else if len(fleet) == 0 {
		progress.Percent = 100
	}
	complete := progress.Completed == progress.Total
	data, err := json.Marshal(map[string]interface{}{"success": complete, "userId": userID, "nodes": result})
	if err != nil {
		return err
	}
	return jobs.SaveResult(s.db.WithContext(ctx), job, connectionJobResult{IsFailed: !complete, Progress: &progress, Result: data})
}

func (s *StubHandler) runConnectionsByNode(ctx context.Context, job *database.Job) error {
	var node database.Node
	err := s.db.WithContext(ctx).Where("uuid = ?", job.EntityID).First(&node).Error
	notFound := errors.Is(err, gorm.ErrRecordNotFound)
	if err != nil && !notFound {
		return err
	}
	var raw []nodes.NodeUserSession
	if !notFound {
		client := s.getNodeClient()
		if client == nil {
			err = errors.New("node client unavailable")
		} else {
			raw, err = client.GetUsersIPListContext(ctx, &node)
		}
	}
	users := make([]nodeConnectionUser, 0, len(raw))
	for _, user := range raw {
		users = append(users, nodeConnectionUser{UserID: user.UserID, IPs: connectionIPs(user.IPs)})
	}
	data, encodeErr := json.Marshal(map[string]interface{}{"success": err == nil, "nodeUuid": job.EntityID, "users": users})
	if encodeErr != nil {
		return encodeErr
	}
	return jobs.SaveResult(s.db.WithContext(ctx), job, connectionJobResult{IsFailed: err != nil, Result: data})
}
