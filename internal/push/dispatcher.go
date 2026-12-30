package push

import (
	"context"
	"encoding/json"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
)

const (
	queueCapacity          = 256
	workerCount            = 4
	DispatcherDrainTimeout = 5 * time.Second
	lookupTimeout          = 5 * time.Second
	targetTimeout          = 6 * time.Second
)

type Job struct {
	Kind     string
	RoomID   uuid.UUID
	SenderID uuid.UUID
	Title    string
	Body     string
}

type DispatcherDeps struct {
	Repo   Repository
	Sender *Sender
	Rooms  RoomInfoReader
	Voice  VoiceParticipantsReader
}

type Dispatcher struct {
	repo         Repository
	sender       *Sender
	rooms        RoomInfoReader
	voice        VoiceParticipantsReader
	jobs         chan Job
	wg           sync.WaitGroup
	done         chan struct{}
	stopCtx      context.Context
	stopCancel   context.CancelFunc
	drainTimeout time.Duration
	pending      atomic.Int64
	stopped      atomic.Bool

	mu     sync.Mutex
	closed bool
}

func NewDispatcher(deps DispatcherDeps) *Dispatcher {
	stopCtx, stopCancel := context.WithCancel(context.Background())
	d := &Dispatcher{
		repo:         deps.Repo,
		sender:       deps.Sender,
		rooms:        deps.Rooms,
		voice:        deps.Voice,
		jobs:         make(chan Job, queueCapacity),
		done:         make(chan struct{}),
		stopCtx:      stopCtx,
		stopCancel:   stopCancel,
		drainTimeout: DispatcherDrainTimeout,
	}
	d.wg.Add(workerCount)
	for i := 0; i < workerCount; i++ {
		go d.worker()
	}
	go func() {
		d.wg.Wait()
		close(d.done)
	}()
	return d
}

func (d *Dispatcher) Enqueue(job Job) bool {
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		log.Printf("push.dropped level=warn reason=dispatcher_closed kind=%s room_id=%s", job.Kind, job.RoomID)
		return false
	}
	defer d.mu.Unlock()

	d.pending.Add(1)
	select {
	case d.jobs <- job:
		return true
	default:
		d.pending.Add(-1)
		log.Printf("push.queue_full level=warn capacity=%d kind=%s room_id=%s", queueCapacity, job.Kind, job.RoomID)
		return false
	}
}

func (d *Dispatcher) Close(ctx context.Context) {
	d.mu.Lock()
	if !d.closed {
		d.closed = true
		close(d.jobs)
	}
	d.mu.Unlock()

	drainCtx, cancel := context.WithTimeout(ctx, d.drainTimeout)
	defer cancel()

	select {
	case <-d.done:
		d.stopCancel()
		return
	case <-drainCtx.Done():
	}

	d.stopped.Store(true)
	d.stopCancel()
	<-d.done

	if undelivered := d.pending.Load(); undelivered > 0 {
		log.Printf("push.drain_timeout level=error undelivered=%d timeout=%s", undelivered, d.drainTimeout)
	}
}

func (d *Dispatcher) worker() {
	defer d.wg.Done()
	for job := range d.jobs {
		if d.stopped.Load() {
			continue
		}
		d.process(job)
		d.pending.Add(-1)
	}
}

func (d *Dispatcher) process(job Job) {
	lookupCtx, cancelLookup := context.WithTimeout(d.stopCtx, lookupTimeout)
	info, err := d.rooms.GetRoomInfo(lookupCtx, job.RoomID)
	if err != nil {
		cancelLookup()
		log.Printf("push.room_lookup_failed level=error kind=%s room_id=%s err=%q", job.Kind, job.RoomID, err)
		return
	}

	if job.Title == "" {
		job.Title = info.Name
	}

	params, shouldSend := d.buildTargetParams(lookupCtx, job, info)
	if !shouldSend {
		cancelLookup()
		return
	}
	targets, err := d.repo.ListPushTargetsForRoom(lookupCtx, params)
	cancelLookup()
	if err != nil {
		log.Printf("push.list_targets_failed level=error kind=%s room_id=%s err=%q", job.Kind, job.RoomID, err)
		return
	}
	if len(targets) == 0 {
		return
	}

	payload, err := json.Marshal(BuildNotification(job))
	if err != nil {
		log.Printf("push.marshal_failed level=error kind=%s room_id=%s err=%q", job.Kind, job.RoomID, err)
		return
	}

	for _, row := range targets {
		if d.stopped.Load() || d.stopCtx.Err() != nil {
			return
		}
		targetCtx, cancelTarget := context.WithTimeout(d.stopCtx, targetTimeout)
		d.sender.Deliver(targetCtx, Target{
			UserID:              row.UserID,
			RoomID:              job.RoomID,
			Kind:                job.Kind,
			Endpoint:            row.Endpoint,
			P256dh:              row.P256dh,
			Auth:                row.Auth,
			ConsecutiveFailures: row.ConsecutiveFailures,
		}, payload)
		cancelTarget()
	}
}

func (d *Dispatcher) buildTargetParams(ctx context.Context, job Job, info RoomInfo) (ListPushTargetsForRoomParams, bool) {
	params := ListPushTargetsForRoomParams{
		SenderID:  job.SenderID,
		StaffOnly: info.StaffOnly,
	}
	if job.Kind != KindChat || !info.HasVoice || d.voice == nil {
		return params, true
	}

	ids, err := d.voice.ActiveUserIDs(ctx, job.RoomID)
	if err != nil {
		log.Printf("push.voice_snapshot_failed level=error kind=%s room_id=%s err=%q", job.Kind, job.RoomID, err)
		return ListPushTargetsForRoomParams{}, false
	}
	if len(ids) == 0 {
		log.Printf("push.voice_participants_empty kind=%s room_id=%s action=skip", job.Kind, job.RoomID)
		return ListPushTargetsForRoomParams{}, false
	}
	params.RestrictToUsers = true
	params.UserIds = ids
	return params, true
}
