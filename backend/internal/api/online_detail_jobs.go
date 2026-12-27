package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/nianzhibai/91/backend/internal/catalog"
	"github.com/nianzhibai/91/backend/internal/onlinesource"
)

const (
	onlineDetailCapacity    = 20
	onlineDetailParallel    = 2
	onlineDetailResultBytes = 512 << 10
	onlineDetailResultCount = 100
	onlineDetailCacheBytes  = 64 << 20
)

var onlineDetailID = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,159}$`)
var errOnlineDetailFull = errors.New("NJAV详情任务已达20个，请等待已接纳的任务完成")
var errOnlineDetailMissing = errors.New("详情任务不存在或已过期")

// Only normalized public detail fields are retained, never raw HTML or credentials.
type onlineDetailJob struct {
	ID        string           `json:"id"`
	State     string           `json:"state"`
	Error     string           `json:"error,omitempty"`
	Detail    *OnlineDetailDTO `json:"detail,omitempty"`
	ExpiresAt int64            `json:"expiresAt"`
	Owner     int64            `json:"owner"`
	Item      string           `json:"item"`
	Revision  string           `json:"revision"`
	Created   int64            `json:"created"`
	Finished  int64            `json:"finished,omitempty"`
}

type onlineDetailJobDTO struct {
	ID        string           `json:"id"`
	State     string           `json:"state"`
	Position  int              `json:"position"`
	Detail    *OnlineDetailDTO `json:"detail,omitempty"`
	Error     string           `json:"error,omitempty"`
	ExpiresAt int64            `json:"expiresAt"`
}

type onlineDetailJobs struct {
	mu           sync.Mutex
	ctx          context.Context
	stop         context.CancelFunc
	done         chan struct{}
	wg           sync.WaitGroup
	cat          *catalog.Catalog
	sources      *onlinesource.Registry
	jobs         map[string]*onlineDetailJob
	running      map[string]context.CancelFunc
	completed    map[string]*onlineDetailJob
	wake         chan struct{}
	lastOwner    int64
	queueTTL     time.Duration
	executionTTL time.Duration
	resultTTL    time.Duration
	now          func() time.Time
}

func (s *Server) StartOnlineDetailJobs(ctx context.Context) error {
	q, err := newOnlineDetailJobs(ctx, s.Catalog, s.OnlineSources)
	if err != nil {
		return err
	}
	s.onlineDetails = q
	return nil
}

func (s *Server) CloseOnlineDetailJobs() {
	if s.onlineDetails != nil {
		s.onlineDetails.stop()
		<-s.onlineDetails.done
		s.onlineDetails.wg.Wait()
	}
}

func newOnlineDetailJobs(ctx context.Context, cat *catalog.Catalog, sources *onlinesource.Registry) (*onlineDetailJobs, error) {
	if cat == nil || sources == nil {
		return nil, errors.New("详情任务存储不可用")
	}
	ctx, stop := context.WithCancel(ctx)
	q := &onlineDetailJobs{ctx: ctx, stop: stop, cat: cat, sources: sources,
		jobs: make(map[string]*onlineDetailJob), running: make(map[string]context.CancelFunc),
		completed: make(map[string]*onlineDetailJob), wake: make(chan struct{}, 1), done: make(chan struct{}),
		queueTTL: 20 * time.Minute, executionTTL: 120 * time.Second, resultTTL: 30 * time.Minute, now: time.Now}
	records, err := cat.LoadOnlineDetailJobs(ctx)
	if err != nil {
		stop()
		return nil, err
	}
	for _, raw := range records {
		var job onlineDetailJob
		if err := json.Unmarshal(raw, &job); err != nil {
			stop()
			return nil, err
		}
		if job.State == "running" {
			// An interrupted browser is not silently replayed. The private worker
			// independently quarantines unknown cleanup before granting a new slot.
			job.State, job.Error, job.Detail = "failed", "服务曾中断，请重新提交详情任务", nil
			job.Finished = q.now().UnixNano()
			job.ExpiresAt = q.now().Add(q.resultTTL).UnixMilli()
			if err := q.save(&job); err != nil {
				stop()
				return nil, err
			}
		}
		q.jobs[job.ID] = &job
	}
	go q.loop()
	return q, nil
}

func (q *onlineDetailJobs) save(job *onlineDetailJob) error {
	raw, err := json.Marshal(job)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(q.ctx), 5*time.Second)
	defer cancel()
	return q.cat.SaveOnlineDetailJob(ctx, job.ID, job.Owner, job.State, raw)
}

func onlineDetailRevision(source *onlinesource.Source) (string, error) {
	content, err := os.ReadFile(source.ScriptPath())
	if err != nil {
		return "", err
	}
	definition, err := json.Marshal(source.Definition())
	if err != nil {
		return "", err
	}
	h := sha256.New()
	h.Write([]byte("normalized-detail-v1\x00"))
	h.Write(content)
	h.Write(definition)
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (q *onlineDetailJobs) notify() {
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (q *onlineDetailJobs) submit(owner int64, item, revision string) (onlineDetailJobDTO, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if err := q.ctx.Err(); err != nil {
		return onlineDetailJobDTO{}, err
	}
	if err := q.prune(); err != nil {
		return onlineDetailJobDTO{}, err
	}
	pending := 0
	for _, job := range q.jobs {
		if job.Owner == owner && job.Item == item && job.Revision == revision &&
			(job.State == "queued" || job.State == "running" || job.State == "ready") {
			return q.dto(job), nil
		}
		if job.State == "queued" || job.State == "running" || q.running[job.ID] != nil {
			pending++
		}
	}
	if pending >= onlineDetailCapacity {
		return onlineDetailJobDTO{}, errOnlineDetailFull
	}
	job := &onlineDetailJob{ID: uuid.NewString(), Owner: owner, Item: item, Revision: revision,
		State: "queued", Created: q.now().UnixNano(), ExpiresAt: q.now().Add(q.queueTTL).UnixMilli()}
	if err := q.save(job); err != nil {
		return onlineDetailJobDTO{}, err
	}
	q.jobs[job.ID] = job
	log.Printf("[njav-detail] job=%s state=queued pending=%d", job.ID, pending+1)
	q.notify()
	return q.dto(job), nil
}

func (q *onlineDetailJobs) dto(job *onlineDetailJob) onlineDetailJobDTO {
	position := 0
	if job.State == "queued" {
		for _, queued := range q.queued() {
			position++
			if queued.ID == job.ID {
				break
			}
		}
	}
	return onlineDetailJobDTO{ID: job.ID, State: job.State, Position: position,
		Detail: job.Detail, Error: job.Error, ExpiresAt: job.ExpiresAt}
}

func (q *onlineDetailJobs) queued() []*onlineDetailJob {
	var jobs []*onlineDetailJob
	for _, job := range q.jobs {
		if job.State == "queued" {
			jobs = append(jobs, job)
		}
	}
	sort.Slice(jobs, func(i, j int) bool { return jobs[i].Created < jobs[j].Created })
	return jobs
}

func (q *onlineDetailJobs) lookup(owner int64, id, revision string, cancelJob bool) (onlineDetailJobDTO, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	job := q.jobs[id]
	if job == nil || job.Owner != owner || job.Revision != revision {
		return onlineDetailJobDTO{}, errOnlineDetailMissing
	}
	if job.State != "queued" && job.State != "running" && job.ExpiresAt <= q.now().UnixMilli() {
		return onlineDetailJobDTO{}, errOnlineDetailMissing
	}
	if cancelJob && (job.State == "queued" || job.State == "running") {
		copy := *job
		copy.State, copy.Error, copy.Finished = "canceled", "详情任务已取消", q.now().UnixNano()
		copy.ExpiresAt = q.now().Add(q.resultTTL).UnixMilli()
		if err := q.save(&copy); err != nil {
			return onlineDetailJobDTO{}, err
		}
		q.jobs[id], job = &copy, &copy
		if cancel := q.running[id]; cancel != nil {
			cancel()
		}
		q.notify()
	}
	return q.dto(job), nil
}

func (q *onlineDetailJobs) cancelQueued(owner int64) (int, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	count := 0
	for id, job := range q.jobs {
		if job.Owner != owner || job.State != "queued" {
			continue
		}
		copy := *job
		copy.State, copy.Error, copy.Finished = "canceled", "详情任务已取消", q.now().UnixNano()
		copy.ExpiresAt = q.now().Add(q.resultTTL).UnixMilli()
		if err := q.save(&copy); err != nil {
			return count, err
		}
		q.jobs[id] = &copy
		count++
	}
	q.notify()
	return count, nil
}

func (q *onlineDetailJobs) prune() error {
	now := q.now().UnixMilli()
	var finished []*onlineDetailJob
	bytes := 0
	for id, job := range q.jobs {
		if _, active := q.running[id]; active {
			continue
		}
		if job.State == "queued" {
			if job.ExpiresAt <= now {
				copy := *job
				copy.State, copy.Error, copy.Finished = "failed", "详情排队已超过20分钟", q.now().UnixNano()
				copy.ExpiresAt = q.now().Add(q.resultTTL).UnixMilli()
				if err := q.save(&copy); err != nil {
					return err
				}
				q.jobs[id], job = &copy, &copy
			} else {
				continue
			}
		}
		if job.ExpiresAt <= now {
			if err := q.cat.DeleteOnlineDetailJob(q.ctx, id); err != nil {
				return err
			}
			delete(q.jobs, id)
			continue
		}
		finished = append(finished, job)
		raw, _ := json.Marshal(job)
		bytes += len(raw)
	}
	sort.Slice(finished, func(i, j int) bool { return finished[i].Finished < finished[j].Finished })
	for len(finished) > onlineDetailResultCount || bytes > onlineDetailCacheBytes {
		job := finished[0]
		if err := q.cat.DeleteOnlineDetailJob(q.ctx, job.ID); err != nil {
			return err
		}
		raw, _ := json.Marshal(job)
		bytes -= len(raw)
		delete(q.jobs, job.ID)
		finished = finished[1:]
	}
	return nil
}

func (q *onlineDetailJobs) saveCompleted() {
	for id, result := range q.completed {
		if current := q.jobs[id]; current.State == "canceled" {
			result = current
		}
		if err := q.save(result); err != nil {
			continue
		}
		q.jobs[id] = result
		delete(q.completed, id)
		delete(q.running, id)
		log.Printf("[njav-detail] job=%s state=%s", id, result.State)
	}
}

func (q *onlineDetailJobs) loop() {
	defer close(q.done)
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-q.ctx.Done():
			q.mu.Lock()
			for _, cancel := range q.running {
				cancel()
			}
			q.mu.Unlock()
			q.wg.Wait()
			q.mu.Lock()
			q.saveCompleted()
			q.mu.Unlock()
			return
		case <-q.wake:
		case <-tick.C:
		}
		q.mu.Lock()
		q.saveCompleted()
		err := q.prune()
		for err == nil && q.ctx.Err() == nil && len(q.running) < onlineDetailParallel {
			queued := q.queued()
			if len(queued) == 0 {
				break
			}
			next := queued[0]
			for _, job := range queued {
				if job.Owner != q.lastOwner {
					next = job
					break
				}
			}
			copy := *next
			copy.State = "running"
			copy.ExpiresAt = q.now().Add(q.executionTTL).UnixMilli()
			if err = q.save(&copy); err != nil {
				break
			}
			runCtx, cancel := context.WithTimeout(q.ctx, q.executionTTL)
			q.running[copy.ID], q.jobs[copy.ID], q.lastOwner = cancel, &copy, copy.Owner
			q.wg.Add(1)
			go q.execute(runCtx, copy)
			log.Printf("[njav-detail] job=%s state=running active=%d", copy.ID, len(q.running))
		}
		if err != nil {
			log.Printf("[njav-detail] persistence unavailable; dispatch paused")
		}
		q.mu.Unlock()
	}
}

func (q *onlineDetailJobs) execute(ctx context.Context, job onlineDetailJob) {
	defer q.wg.Done()
	var detail OnlineDetailDTO
	source, ok := q.sources.Get("njavtv")
	var err error
	if !ok {
		err = errors.New("NJAV源已停用")
	} else {
		var revision string
		revision, err = onlineDetailRevision(source)
		if err == nil && revision != job.Revision {
			err = errors.New("NJAV源已更新，请重新提交")
		}
		if err == nil {
			var raw json.RawMessage
			raw, err = source.Call(onlinesource.WithOwner(ctx, job.Owner), "detail", map[string]any{"id": job.Item})
			if err == nil {
				err = json.Unmarshal(raw, &detail)
			}
			if err == nil && (detail.ID != job.Item || strings.TrimSpace(detail.Title) == "") {
				err = errors.New("详情结果无效")
			}
		}
	}
	if err == nil {
		if detail.Groups == nil {
			detail.Groups = []OnlineLineDTO{}
		}
		raw, marshalErr := json.Marshal(detail)
		if marshalErr != nil || len(raw) > onlineDetailResultBytes {
			err = errors.New("详情结果过大或无效")
		}
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	q.running[job.ID]()
	if current := q.jobs[job.ID]; current.State == "canceled" {
		job = *current
	} else if err != nil {
		job.State, job.Error, job.Detail = "failed", "NJAV详情处理失败，请重新提交", nil
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			job.Error = "NJAV详情执行超时"
		}
	} else {
		job.State, job.Detail = "ready", &detail
	}
	job.Finished = q.now().UnixNano()
	job.ExpiresAt = q.now().Add(q.resultTTL).UnixMilli()
	q.completed[job.ID] = &job
	// Do not release the dispatch slot until the terminal result is durable.
	q.notify()
}

func (s *Server) onlineDetailJobRequest(w http.ResponseWriter, r *http.Request) (*onlineDetailJobs, int64, string, bool) {
	source, ok := s.onlineSource(w, r)
	if !ok {
		return nil, 0, "", false
	}
	if source.ID() != "njavtv" {
		writeErr(w, r, 404, errors.New("该源不支持详情任务"))
		return nil, 0, "", false
	}
	owner := currentSessionUserID(r.Context(), s.Catalog, r)
	if owner == 0 {
		writeErr(w, r, 401, errors.New("请先登录"))
		return nil, 0, "", false
	}
	if s.onlineDetails == nil {
		writeErr(w, r, 503, errors.New("详情任务服务不可用"))
		return nil, 0, "", false
	}
	revision, err := onlineDetailRevision(source)
	if err != nil {
		writeErr(w, r, 503, errors.New("详情源暂不可用"))
		return nil, 0, "", false
	}
	w.Header().Set("Cache-Control", "no-store")
	return s.onlineDetails, owner, revision, true
}

func (s *Server) handleOnlineDetailJobs(w http.ResponseWriter, r *http.Request) {
	q, owner, revision, ok := s.onlineDetailJobRequest(w, r)
	if !ok {
		return
	}
	if r.Method == http.MethodDelete {
		count, err := q.cancelQueued(owner)
		if err != nil {
			writeErr(w, r, 503, errors.New("取消排队任务失败"))
			return
		}
		writeJSON(w, 200, map[string]int{"canceled": count})
		return
	}
	var body struct {
		ID string `json:"id"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil || !onlineDetailID.MatchString(body.ID) {
		writeErr(w, r, 400, errors.New("详情id无效"))
		return
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		writeErr(w, r, 400, errors.New("请求无效"))
		return
	}
	job, err := q.submit(owner, body.ID, revision)
	if err != nil {
		if errors.Is(err, errOnlineDetailFull) {
			writeErr(w, r, 429, err)
		} else {
			writeErr(w, r, 503, errors.New("详情任务未能保存，请重试"))
		}
		return
	}
	status := http.StatusAccepted
	if job.State == "ready" {
		status = http.StatusOK
	}
	s.writeOnlineDetailJob(w, r, status, job)
}

func (s *Server) handleOnlineDetailJob(w http.ResponseWriter, r *http.Request) {
	q, owner, revision, ok := s.onlineDetailJobRequest(w, r)
	if !ok {
		return
	}
	job, err := q.lookup(owner, chi.URLParam(r, "jobID"), revision, r.Method == http.MethodDelete)
	if err != nil {
		if errors.Is(err, errOnlineDetailMissing) {
			writeErr(w, r, 404, err)
		} else {
			writeErr(w, r, 503, errors.New("详情任务暂不可用"))
		}
		return
	}
	s.writeOnlineDetailJob(w, r, 200, job)
}

func (s *Server) writeOnlineDetailJob(w http.ResponseWriter, r *http.Request, status int, job onlineDetailJobDTO) {
	if job.Detail != nil {
		// Decode a copy before applying live download markers to the cached result.
		raw, _ := json.Marshal(job.Detail)
		var detail OnlineDetailDTO
		if err := json.Unmarshal(raw, &detail); err != nil {
			writeErr(w, r, 503, errors.New("详情结果无法读取"))
			return
		}
		if err := s.decorateOnlineDetail(r.Context(), "njavtv", &detail); err != nil {
			writeErr(w, r, 503, errors.New("详情下载状态暂不可用"))
			return
		}
		job.Detail = &detail
	}
	writeJSON(w, status, job)
}
