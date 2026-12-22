package queue

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func makeReplayEnvelope(t *testing.T, id, jobName string, data any, dispatchedAt int64) []byte {
	t.Helper()
	rawData, err := json.Marshal(data)
	if err != nil {
		t.Fatalf("marshal replay data: %v", err)
	}
	raw, err := json.Marshal(Envelope{
		ID:           id,
		Job:          jobName,
		Data:         rawData,
		DispatchedAt: dispatchedAt,
	})
	if err != nil {
		t.Fatalf("marshal replay envelope: %v", err)
	}
	return raw
}

func makeDeadLetterPayload(t *testing.T, originalID, jobName, targetQueue string, envPayload []byte) []byte {
	t.Helper()
	raw, err := json.Marshal(DeadLetter{
		ID:       originalID,
		Job:      jobName,
		Queue:    targetQueue,
		Payload:  append(json.RawMessage(nil), envPayload...),
		Attempts: 2,
		Error:    "previous failure",
		FailedAt: 1000,
	})
	if err != nil {
		t.Fatalf("marshal dead letter: %v", err)
	}
	return raw
}

func newRetryDeadLetterQueue(t *testing.T, name, dlq string, reserved Reserved, pushErr error, jobs ...any) (*Queue, *workerFakeDriver) {
	t.Helper()
	var returned atomic.Bool
	drv := &workerFakeDriver{
		pushErr: pushErr,
		reserveFn: func(context.Context, []string) (Reserved, error) {
			if returned.Swap(true) {
				return nil, nil
			}
			return reserved, nil
		},
	}
	cfg := coreBaseConfig(name)
	cfg.DLQ = dlq
	return newWorkerQueue(t, drv, cfg, nil, jobs...), drv
}

func TestDeadLetter(t *testing.T) {
	ctx := context.Background()

	t.Run("permanent failure pushes dead letter then deletes original", func(t *testing.T) {
		var buf bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
		payload := workerTestPayload(t, "id-dlq-1", "coreTunedJob", coreTunedJob{Fail: true})
		reserved := &workerFakeReserved{
			queue:        "default",
			payload:      payload,
			attempts:     3,
			deleteResult: true,
		}
		drv := &workerFakeDriver{reserveFn: func(context.Context, []string) (Reserved, error) {
			return reserved, nil
		}}
		cfg := coreBaseConfig("core_dlq_worker")
		cfg.MaxAttempts = 3
		cfg.DLQ = "failed"
		q := newWorkerQueue(t, drv, cfg, logger, coreTunedJob{})

		before := time.Now().UnixMilli()
		res, err := q.Worker().Work(ctx)
		after := time.Now().UnixMilli()
		if err != nil {
			t.Fatalf("Work: %v", err)
		}
		if res.Outcome != OutcomeFailed || res.Err == nil || !strings.Contains(res.Err.Error(), "tuned failed") {
			t.Fatalf("res = %+v", res)
		}

		pushes, pushCtxErrs := drv.snapshotPushes()
		if len(pushes) != 1 {
			t.Fatalf("pushes = %d, want 1", len(pushes))
		}
		push := pushes[0]
		if push.queue != "failed" || push.delay != 0 || !coreIDPattern.MatchString(push.id) {
			t.Fatalf("push = %+v", push)
		}
		if push.id == "id-dlq-1" {
			t.Fatal("dead letter transport id must differ from original job id")
		}
		if len(pushCtxErrs) != 1 || pushCtxErrs[0] != nil {
			t.Fatalf("push ctx errors = %v", pushCtxErrs)
		}

		var dead DeadLetter
		if err := json.Unmarshal(push.payload, &dead); err != nil {
			t.Fatalf("decode dead letter: %v", err)
		}
		if dead.ID != "id-dlq-1" || dead.Job != "coreTunedJob" || dead.Queue != "default" ||
			dead.Attempts != 3 || !strings.Contains(dead.Error, "tuned failed") {
			t.Fatalf("dead letter = %+v", dead)
		}
		if dead.FailedAt < before || dead.FailedAt > after {
			t.Fatalf("FailedAt = %d, want within [%d, %d]", dead.FailedAt, before, after)
		}
		if string(dead.Payload) != string(payload) {
			t.Fatalf("dead payload mutated:\n got %s\nwant %s", dead.Payload, payload)
		}

		deleteCalls, deleteErrs, _ := reserved.deleteState()
		if deleteCalls != 1 || len(deleteErrs) != 1 || deleteErrs[0] != nil {
			t.Fatalf("delete calls=%d ctxErrs=%v", deleteCalls, deleteErrs)
		}
		releaseCalls, _, _, _ := reserved.releaseState()
		if releaseCalls != 0 {
			t.Fatalf("release calls = %d, want 0", releaseCalls)
		}

		records := parseLogRecords(t, buf.Bytes())
		rec := findLogRecord(records, "queue job failed")
		if rec == nil {
			t.Fatalf("missing final failure log: %s", buf.String())
		}
		if rec["level"] != "ERROR" || rec["component"] != "queue" || rec["job"] != "coreTunedJob" ||
			rec["id"] != "id-dlq-1" || rec["queue"] != "default" ||
			rec["attempts"] != float64(3) || rec["dlq"] != "failed" {
			t.Fatalf("final failure log = %v", rec)
		}
	})

	t.Run("dead letter push failure keeps original task", func(t *testing.T) {
		sentinel := errors.New("dlq push boom")
		reserved := &workerFakeReserved{
			queue:        "default",
			payload:      workerTestPayload(t, "id-dlq-fail", "coreTunedJob", coreTunedJob{Fail: true}),
			attempts:     3,
			deleteResult: true,
		}
		drv := &workerFakeDriver{
			pushErr: sentinel,
			reserveFn: func(context.Context, []string) (Reserved, error) {
				return reserved, nil
			},
		}
		cfg := coreBaseConfig("core_dlq_push_fail")
		cfg.MaxAttempts = 3
		cfg.DLQ = "failed"
		q := newWorkerQueue(t, drv, cfg, nil, coreTunedJob{})
		res, err := q.Worker().Work(ctx)
		if !errors.Is(err, sentinel) {
			t.Fatalf("Work err = %v, want %v", err, sentinel)
		}
		if res.Outcome != OutcomeFailed || res.Err == nil {
			t.Fatalf("res = %+v", res)
		}
		deleteCalls, _, _ := reserved.deleteState()
		if deleteCalls != 0 {
			t.Fatalf("delete calls = %d, want 0", deleteCalls)
		}
		pushes, _ := drv.snapshotPushes()
		if len(pushes) != 0 {
			t.Fatalf("pushes = %d, want 0", len(pushes))
		}
	})

	t.Run("DLQ disabled falls back to Failer or Delete", func(t *testing.T) {
		reserved := &workerFakeReserved{
			queue:        "default",
			payload:      workerTestPayload(t, "id-no-dlq-delete", "coreTunedJob", coreTunedJob{Fail: true}),
			attempts:     3,
			deleteResult: true,
		}
		drv := &workerFakeDriver{reserveFn: func(context.Context, []string) (Reserved, error) {
			return reserved, nil
		}}
		cfg := coreBaseConfig("core_dlq_off_delete")
		cfg.MaxAttempts = 3
		cfg.DLQ = ""
		q := newWorkerQueue(t, drv, cfg, nil, coreTunedJob{})
		res, err := q.Worker().Work(ctx)
		if err != nil || res.Outcome != OutcomeFailed {
			t.Fatalf("Work res=%+v err=%v", res, err)
		}
		if calls, _, _ := reserved.deleteState(); calls != 1 {
			t.Fatalf("delete calls = %d, want 1", calls)
		}
		if pushes, _ := drv.snapshotPushes(); len(pushes) != 0 {
			t.Fatalf("pushes = %d, want 0", len(pushes))
		}

		failer := &workerFakeFailerReserved{
			workerFakeReserved: &workerFakeReserved{
				queue:        "default",
				payload:      workerTestPayload(t, "id-no-dlq-failer", "coreTunedJob", coreTunedJob{Fail: true}),
				attempts:     3,
				deleteResult: true,
			},
			failResult: true,
		}
		drv2 := &workerFakeDriver{reserveFn: func(context.Context, []string) (Reserved, error) {
			return failer, nil
		}}
		cfg2 := coreBaseConfig("core_dlq_off_failer")
		cfg2.MaxAttempts = 3
		cfg2.DLQ = ""
		q2 := newWorkerQueue(t, drv2, cfg2, nil, coreTunedJob{})
		res, err = q2.Worker().Work(ctx)
		if err != nil || res.Outcome != OutcomeFailed {
			t.Fatalf("Work failer res=%+v err=%v", res, err)
		}
		failCalls, failErrors, failCtxErrs := failer.failState()
		if failCalls != 1 || len(failErrors) != 1 || !strings.Contains(failErrors[0].Error(), "tuned failed") ||
			len(failCtxErrs) != 1 || failCtxErrs[0] != nil {
			t.Fatalf("fail calls=%d errors=%v ctxErrs=%v", failCalls, failErrors, failCtxErrs)
		}
		if calls, _, _ := failer.deleteState(); calls != 0 {
			t.Fatalf("failer delete calls = %d, want 0", calls)
		}
		if pushes, _ := drv2.snapshotPushes(); len(pushes) != 0 {
			t.Fatalf("failer pushes = %d, want 0", len(pushes))
		}
	})

	t.Run("DLQ forced rule deletes without parsing or executing", func(t *testing.T) {
		var executed atomic.Bool
		key := registerWorkerHook(t, func(context.Context) error {
			executed.Store(true)
			return nil
		})

		var buf bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
		reserved := &workerFakeReserved{
			queue:        "failed",
			payload:      workerTestPayload(t, "id-dlq-rule", "coreHookJob", coreHookJob{Key: key}),
			attempts:     1,
			deleteResult: true,
		}
		drv := &workerFakeDriver{reserveFn: func(context.Context, []string) (Reserved, error) {
			return reserved, nil
		}}
		cfg := coreBaseConfig("core_dlq_forced")
		cfg.DLQ = "failed"
		q := newWorkerQueue(t, drv, cfg, logger, coreHookJob{})
		var events []string
		q = q.
			OnSuccess(func(context.Context, JobSucceeded) { events = append(events, "success") }).
			OnFailure(func(context.Context, JobFailed) { events = append(events, "failure") }).
			OnRetry(func(context.Context, JobRetrying) { events = append(events, "retry") }).
			OnDeadLetter(func(context.Context, JobDeadLettered) { events = append(events, "dead_letter") })

		res, err := q.Worker().Work(ctx)
		if err != nil {
			t.Fatalf("Work: %v", err)
		}
		if !res.Processed || res.Queue != "failed" || res.Attempts != 1 ||
			res.Outcome != OutcomeFailed || !errors.Is(res.Err, ErrDeadLetterQueue) {
			t.Fatalf("res = %+v", res)
		}
		if executed.Load() {
			t.Fatal("job handler executed for a dead-letter reservation")
		}
		if len(events) != 0 {
			t.Fatalf("events fired for DLQ reservation: %v", events)
		}
		if calls, _, _ := reserved.deleteState(); calls != 1 {
			t.Fatalf("delete calls = %d, want 1", calls)
		}
		if pushes, _ := drv.snapshotPushes(); len(pushes) != 0 {
			t.Fatalf("pushes = %d, want 0 (no re-dead-lettering)", len(pushes))
		}
		records := parseLogRecords(t, buf.Bytes())
		rec := findLogRecord(records, "queue worker reserved from dead-letter queue")
		if rec == nil {
			t.Fatalf("missing dlq_in_worker log: %s", buf.String())
		}
		if rec["level"] != "ERROR" || rec["component"] != "queue" || rec["reason"] != "dlq_in_worker" {
			t.Fatalf("dlq_in_worker log = %v", rec)
		}

		failer := &workerFakeFailerReserved{
			workerFakeReserved: &workerFakeReserved{
				queue:        "failed",
				payload:      []byte("{unreadable"),
				attempts:     2,
				deleteResult: true,
			},
			failResult: true,
		}
		drv2 := &workerFakeDriver{reserveFn: func(context.Context, []string) (Reserved, error) {
			return failer, nil
		}}
		cfg2 := coreBaseConfig("core_dlq_forced_failer")
		cfg2.DLQ = "failed"
		q2 := newWorkerQueue(t, drv2, cfg2, nil, coreHookJob{})
		res, err = q2.Worker().Work(ctx)
		if err != nil {
			t.Fatalf("Work failer: %v", err)
		}
		if res.Outcome != OutcomeFailed || !errors.Is(res.Err, ErrDeadLetterQueue) {
			t.Fatalf("res = %+v", res)
		}
		failCalls, failErrors, _ := failer.failState()
		if failCalls != 1 || len(failErrors) != 1 || !errors.Is(failErrors[0], ErrDeadLetterQueue) {
			t.Fatalf("fail calls=%d errors=%v", failCalls, failErrors)
		}
		if calls, _, _ := failer.deleteState(); calls != 1 {
			t.Fatalf("failer delete calls = %d, want 1", calls)
		}
	})

	t.Run("invalid payload and unknown job write dead letters", func(t *testing.T) {
		drv := &workerFakeDriver{}
		var mu sync.Mutex
		var next Reserved
		drv.reserveFn = func(context.Context, []string) (Reserved, error) {
			mu.Lock()
			defer mu.Unlock()
			return next, nil
		}
		cfg := coreBaseConfig("core_dlq_invalid_jobs")
		cfg.MaxAttempts = 3
		cfg.DLQ = "failed"
		q := newWorkerQueue(t, drv, cfg, nil, coreTunedJob{})
		w := q.Worker()

		bad := &workerFakeReserved{
			queue:        "default",
			payload:      []byte("{not-json"),
			attempts:     1,
			deleteResult: true,
		}
		mu.Lock()
		next = bad
		mu.Unlock()
		res, err := w.Work(ctx)
		if err != nil || res.Outcome != OutcomeFailed || res.Err == nil {
			t.Fatalf("bad payload res=%+v err=%v", res, err)
		}
		if calls, _, _ := bad.deleteState(); calls != 1 {
			t.Fatalf("bad payload delete calls = %d", calls)
		}

		unknown := &workerFakeReserved{
			queue:        "default",
			payload:      workerTestPayload(t, "id-ghost", "ghost_job", map[string]any{}),
			attempts:     2,
			deleteResult: true,
		}
		mu.Lock()
		next = unknown
		mu.Unlock()
		res, err = w.Work(ctx)
		if err != nil || res.Outcome != OutcomeFailed || res.ID != "id-ghost" || res.Job != "ghost_job" {
			t.Fatalf("unknown res=%+v err=%v", res, err)
		}
		if calls, _, _ := unknown.deleteState(); calls != 1 {
			t.Fatalf("unknown delete calls = %d", calls)
		}

		rows, err := json.Marshal(Envelope{
			ID:           "id-bad-data",
			Job:          "coreTunedJob",
			Data:         json.RawMessage(`"not-an-object"`),
			DispatchedAt: time.Now().UnixMilli(),
		})
		if err != nil {
			t.Fatalf("marshal bad data envelope: %v", err)
		}
		badData := &workerFakeReserved{queue: "default", payload: rows, attempts: 1, deleteResult: true}
		mu.Lock()
		next = badData
		mu.Unlock()
		res, err = w.Work(ctx)
		if err != nil || res.Outcome != OutcomeFailed {
			t.Fatalf("bad data res=%+v err=%v", res, err)
		}
		if calls, _, _ := badData.deleteState(); calls != 1 {
			t.Fatalf("bad data delete calls = %d", calls)
		}

		pushes, _ := drv.snapshotPushes()
		if len(pushes) != 3 {
			t.Fatalf("pushes = %d, want 3", len(pushes))
		}
		decodeDead := func(i int) DeadLetter {
			var dead DeadLetter
			if err := json.Unmarshal(pushes[i].payload, &dead); err != nil {
				t.Fatalf("decode dead letter %d: %v", i, err)
			}
			return dead
		}
		for i := range pushes {
			if pushes[i].queue != "failed" || pushes[i].delay != 0 {
				t.Fatalf("push[%d] = %+v", i, pushes[i])
			}
		}
		if dead := decodeDead(0); dead.ID != "" || dead.Job != "" || dead.Queue != "default" ||
			dead.Attempts != 1 {
			t.Fatalf("bad payload dead letter = %+v", dead)
		}
		var badRaw string
		if err := json.Unmarshal(decodeDead(0).Payload, &badRaw); err != nil || badRaw != "{not-json" {
			t.Fatalf("bad payload raw = %q err=%v", badRaw, err)
		}
		if dead := decodeDead(1); dead.ID != "id-ghost" || dead.Job != "ghost_job" ||
			dead.Queue != "default" || dead.Attempts != 2 {
			t.Fatalf("unknown dead letter = %+v", dead)
		}
		if dead := decodeDead(2); dead.ID != "id-bad-data" || dead.Job != "coreTunedJob" || dead.Attempts != 1 {
			t.Fatalf("bad data dead letter = %+v", dead)
		}
	})

	t.Run("RetryDeadLetters replays envelopes with new IDs", func(t *testing.T) {
		envRaw := makeReplayEnvelope(t, "old-id", "corePlainJob", corePlainJob{Name: "replay", Count: 2}, 12345)
		deadPayload := makeDeadLetterPayload(t, "old-id", "corePlainJob", "high", envRaw)
		reserved := &workerFakeReserved{
			queue:        "failed",
			payload:      deadPayload,
			attempts:     1,
			deleteResult: true,
		}
		var mu sync.Mutex
		var idx int
		items := []Reserved{reserved}
		drv := &workerFakeDriver{}
		drv.reserveFn = func(ctx context.Context, queues []string) (Reserved, error) {
			mu.Lock()
			defer mu.Unlock()
			if idx >= len(items) {
				return nil, nil
			}
			r := items[idx]
			idx++
			return r, nil
		}
		cfg := coreBaseConfig("core_dlq_retry_basic")
		cfg.DLQ = "failed"
		q := newWorkerQueue(t, drv, cfg, nil, corePlainJob{})

		before := time.Now().UnixMilli()
		count, err := q.RetryDeadLetters(ctx, 0)
		after := time.Now().UnixMilli()
		if err != nil || count != 1 {
			t.Fatalf("RetryDeadLetters = (%d, %v), want (1, nil)", count, err)
		}
		calls := drv.calls()
		if len(calls) < 2 {
			t.Fatalf("reserve calls = %v", calls)
		}
		for _, call := range calls {
			if len(call) != 1 || call[0] != "failed" {
				t.Fatalf("reserve queue = %v, want [failed]", call)
			}
		}
		pushes, pushCtxErrs := drv.snapshotPushes()
		if len(pushes) != 1 {
			t.Fatalf("pushes = %d, want 1", len(pushes))
		}
		push := pushes[0]
		if push.queue != "high" || push.delay != 0 || !coreIDPattern.MatchString(push.id) || push.id == "old-id" {
			t.Fatalf("replayed push = %+v", push)
		}
		if len(pushCtxErrs) != 1 || pushCtxErrs[0] != nil {
			t.Fatalf("push ctx errors = %v", pushCtxErrs)
		}
		var replayed Envelope
		if err := json.Unmarshal(push.payload, &replayed); err != nil {
			t.Fatalf("decode replayed envelope: %v", err)
		}
		if replayed.ID != push.id || replayed.Job != "corePlainJob" ||
			replayed.DispatchedAt < before || replayed.DispatchedAt > after || replayed.DispatchedAt == 12345 {
			t.Fatalf("replayed envelope = %+v", replayed)
		}
		var data corePlainJob
		if err := json.Unmarshal(replayed.Data, &data); err != nil || data.Name != "replay" || data.Count != 2 {
			t.Fatalf("replayed data = %+v err=%v", data, err)
		}
		deleteCalls, deleteErrs, _ := reserved.deleteState()
		if deleteCalls != 1 || len(deleteErrs) != 1 || deleteErrs[0] != nil {
			t.Fatalf("dead letter delete calls=%d ctxErrs=%v", deleteCalls, deleteErrs)
		}
		releaseCalls, _, _, _ := reserved.releaseState()
		if releaseCalls != 0 {
			t.Fatalf("release calls = %d, want 0", releaseCalls)
		}
	})

	t.Run("RetryDeadLetters uses default queue when target is empty", func(t *testing.T) {
		envRaw := makeReplayEnvelope(t, "old-empty", "coreTunedJob", coreTunedJob{}, 1)
		deadPayload := makeDeadLetterPayload(t, "old-empty", "coreTunedJob", "", envRaw)
		reserved := &workerFakeReserved{queue: "failed", payload: deadPayload, attempts: 1, deleteResult: true}
		drv := &workerFakeDriver{}
		var returned atomic.Bool
		drv.reserveFn = func(context.Context, []string) (Reserved, error) {
			if returned.Swap(true) {
				return nil, nil
			}
			return reserved, nil
		}
		cfg := coreBaseConfig("core_dlq_retry_default_queue")
		cfg.Queue = "cfgq"
		cfg.DLQ = "failed"
		q := newWorkerQueue(t, drv, cfg, nil, coreTunedJob{})
		count, err := q.RetryDeadLetters(ctx, 0)
		if err != nil || count != 1 {
			t.Fatalf("RetryDeadLetters = (%d, %v)", count, err)
		}
		pushes, _ := drv.snapshotPushes()
		if len(pushes) != 1 || pushes[0].queue != "cfgq" {
			t.Fatalf("pushes = %+v", pushes)
		}
	})

	t.Run("RetryDeadLetters respects limit", func(t *testing.T) {
		reserved := make([]*workerFakeReserved, 3)
		items := make([]Reserved, 3)
		for i := range reserved {
			envRaw := makeReplayEnvelope(t, "old-limit", "coreTunedJob", coreTunedJob{}, int64(i))
			deadPayload := makeDeadLetterPayload(t, "old-limit", "coreTunedJob", "high", envRaw)
			reserved[i] = &workerFakeReserved{queue: "failed", payload: deadPayload, attempts: 1, deleteResult: true}
			items[i] = reserved[i]
		}
		var mu sync.Mutex
		var idx int
		drv := &workerFakeDriver{}
		drv.reserveFn = func(context.Context, []string) (Reserved, error) {
			mu.Lock()
			defer mu.Unlock()
			if idx >= len(items) {
				return nil, nil
			}
			r := items[idx]
			idx++
			return r, nil
		}
		cfg := coreBaseConfig("core_dlq_retry_limit")
		cfg.DLQ = "failed"
		q := newWorkerQueue(t, drv, cfg, nil, coreTunedJob{})
		count, err := q.RetryDeadLetters(ctx, 2)
		if err != nil || count != 2 {
			t.Fatalf("RetryDeadLetters = (%d, %v), want (2, nil)", count, err)
		}
		if calls := drv.calls(); len(calls) != 2 {
			t.Fatalf("reserve calls = %d, want 2", len(calls))
		}
		if pushes, _ := drv.snapshotPushes(); len(pushes) != 2 {
			t.Fatalf("pushes = %d, want 2", len(pushes))
		}
		for i, r := range reserved {
			calls, _, _ := r.deleteState()
			want := 1
			if i >= 2 {
				want = 0
			}
			if calls != want {
				t.Fatalf("reserved[%d] delete calls = %d, want %d", i, calls, want)
			}
		}
	})

	t.Run("RetryDeadLetters validates DLQ and payloads", func(t *testing.T) {
		envRaw := makeReplayEnvelope(t, "old-valid", "coreTunedJob", coreTunedJob{}, 1)

		disabled := &workerFakeReserved{queue: "failed", payload: []byte("{}"), attempts: 1, deleteResult: true}
		q, drv := newRetryDeadLetterQueue(t, "core_dlq_retry_disabled", "", disabled, nil, coreTunedJob{})
		if count, err := q.RetryDeadLetters(ctx, 0); count != 0 || err == nil || !strings.Contains(err.Error(), "disabled") {
			t.Fatalf("disabled DLQ = (%d, %v)", count, err)
		}
		if calls := drv.calls(); len(calls) != 0 {
			t.Fatalf("disabled DLQ reserve calls = %v", calls)
		}

		sameQueue := &workerFakeReserved{
			queue:        "failed",
			payload:      makeDeadLetterPayload(t, "old-same", "coreTunedJob", "failed", envRaw),
			attempts:     1,
			deleteResult: true,
		}
		q, drv = newRetryDeadLetterQueue(t, "core_dlq_retry_same", "failed", sameQueue, nil, coreTunedJob{})
		if count, err := q.RetryDeadLetters(ctx, 0); count != 0 || err == nil || !strings.Contains(err.Error(), "dead-letter queue") {
			t.Fatalf("target DLQ = (%d, %v)", count, err)
		}
		if calls, _, _ := sameQueue.deleteState(); calls != 0 {
			t.Fatalf("target DLQ delete calls = %d", calls)
		}
		if pushes, _ := drv.snapshotPushes(); len(pushes) != 0 {
			t.Fatalf("target DLQ pushes = %d", len(pushes))
		}

		badDead := &workerFakeReserved{queue: "failed", payload: []byte("not-json"), attempts: 1, deleteResult: true}
		q, _ = newRetryDeadLetterQueue(t, "core_dlq_retry_bad_dead", "failed", badDead, nil, coreTunedJob{})
		if count, err := q.RetryDeadLetters(ctx, 0); count != 0 || err == nil || !strings.Contains(err.Error(), "decode dead letter") {
			t.Fatalf("bad dead letter = (%d, %v)", count, err)
		}
		if calls, _, _ := badDead.deleteState(); calls != 0 {
			t.Fatalf("bad dead letter delete calls = %d", calls)
		}

		badEnvDead := &workerFakeReserved{
			queue:        "failed",
			payload:      makeDeadLetterPayload(t, "old-bad-env", "coreTunedJob", "high", []byte(`"not-an-envelope"`)),
			attempts:     1,
			deleteResult: true,
		}
		q, _ = newRetryDeadLetterQueue(t, "core_dlq_retry_bad_env", "failed", badEnvDead, nil, coreTunedJob{})
		if count, err := q.RetryDeadLetters(ctx, 0); count != 0 || err == nil || !strings.Contains(err.Error(), "decode dead letter envelope") {
			t.Fatalf("bad envelope = (%d, %v)", count, err)
		}
		if calls, _, _ := badEnvDead.deleteState(); calls != 0 {
			t.Fatalf("bad envelope delete calls = %d", calls)
		}

		wrongQueue := &workerFakeReserved{
			queue:        "other",
			payload:      makeDeadLetterPayload(t, "old-wrong", "coreTunedJob", "high", envRaw),
			attempts:     1,
			deleteResult: true,
		}
		q, _ = newRetryDeadLetterQueue(t, "core_dlq_retry_wrong_queue", "failed", wrongQueue, nil, coreTunedJob{})
		if count, err := q.RetryDeadLetters(ctx, 0); count != 0 || err == nil || !strings.Contains(err.Error(), "from dead-letter queue") {
			t.Fatalf("wrong queue = (%d, %v)", count, err)
		}
		if calls, _, _ := wrongQueue.deleteState(); calls != 0 {
			t.Fatalf("wrong queue delete calls = %d", calls)
		}

		sentinel := errors.New("reserve boom")
		drvErr := &workerFakeDriver{reserveFn: func(context.Context, []string) (Reserved, error) {
			return nil, sentinel
		}}
		cfgErr := coreBaseConfig("core_dlq_retry_reserve_err")
		cfgErr.DLQ = "failed"
		q = newWorkerQueue(t, drvErr, cfgErr, nil, coreTunedJob{})
		if count, err := q.RetryDeadLetters(ctx, 0); count != 0 || !errors.Is(err, sentinel) {
			t.Fatalf("reserve error = (%d, %v)", count, err)
		}
	})

	t.Run("RetryDeadLetters push failure releases dead letter", func(t *testing.T) {
		sentinel := errors.New("replay push boom")
		envRaw := makeReplayEnvelope(t, "old-push-fail", "coreTunedJob", coreTunedJob{}, 1)
		reserved := &workerFakeReserved{
			queue:        "failed",
			payload:      makeDeadLetterPayload(t, "old-push-fail", "coreTunedJob", "high", envRaw),
			attempts:     1,
			deleteResult: true,
		}
		q, drv := newRetryDeadLetterQueue(t, "core_dlq_retry_push_fail", "failed", reserved, sentinel, coreTunedJob{})
		count, err := q.RetryDeadLetters(ctx, 0)
		if count != 0 || !errors.Is(err, sentinel) {
			t.Fatalf("RetryDeadLetters = (%d, %v)", count, err)
		}
		releaseCalls, delays, ctxErrs, _ := reserved.releaseState()
		if releaseCalls != 1 || len(delays) != 1 || delays[0] != 0 || len(ctxErrs) != 1 || ctxErrs[0] != nil {
			t.Fatalf("release calls=%d delays=%v ctxErrs=%v", releaseCalls, delays, ctxErrs)
		}
		if calls, _, _ := reserved.deleteState(); calls != 0 {
			t.Fatalf("delete calls = %d, want 0", calls)
		}
		if pushes, _ := drv.snapshotPushes(); len(pushes) != 0 {
			t.Fatalf("pushes = %d, want 0", len(pushes))
		}
	})

	t.Run("RetryDeadLetters delete failure or lease lost returns error", func(t *testing.T) {
		envRaw := makeReplayEnvelope(t, "old-del-fail", "coreTunedJob", coreTunedJob{}, 1)
		sentinel := errors.New("delete boom")
		reserved := &workerFakeReserved{
			queue:        "failed",
			payload:      makeDeadLetterPayload(t, "old-del-fail", "coreTunedJob", "high", envRaw),
			attempts:     1,
			deleteResult: true,
			deleteErr:    sentinel,
		}
		q, drv := newRetryDeadLetterQueue(t, "core_dlq_retry_delete_err", "failed", reserved, nil, coreTunedJob{})
		count, err := q.RetryDeadLetters(ctx, 0)
		if count != 0 || !errors.Is(err, sentinel) {
			t.Fatalf("delete error = (%d, %v)", count, err)
		}
		if pushes, _ := drv.snapshotPushes(); len(pushes) != 1 {
			t.Fatalf("pushes = %d, want 1", len(pushes))
		}

		envRaw2 := makeReplayEnvelope(t, "old-del-false", "coreTunedJob", coreTunedJob{}, 1)
		reserved2 := &workerFakeReserved{
			queue:        "failed",
			payload:      makeDeadLetterPayload(t, "old-del-false", "coreTunedJob", "high", envRaw2),
			attempts:     1,
			deleteResult: false,
		}
		q2, drv2 := newRetryDeadLetterQueue(t, "core_dlq_retry_delete_false", "failed", reserved2, nil, coreTunedJob{})
		count, err = q2.RetryDeadLetters(ctx, 0)
		if count != 0 || !errors.Is(err, ErrLeaseLost) {
			t.Fatalf("delete false = (%d, %v)", count, err)
		}
		if calls, _, _ := reserved2.deleteState(); calls != 1 {
			t.Fatalf("delete calls = %d, want 1", calls)
		}
		if pushes, _ := drv2.snapshotPushes(); len(pushes) != 1 {
			t.Fatalf("pushes = %d, want 1", len(pushes))
		}
	})

	t.Run("RetryDeadLetters settles with WithoutCancel when caller cancels", func(t *testing.T) {
		envRaw := makeReplayEnvelope(t, "old-cancel", "coreTunedJob", coreTunedJob{}, 1)
		reserved := &workerFakeReserved{
			queue:        "failed",
			payload:      makeDeadLetterPayload(t, "old-cancel", "coreTunedJob", "high", envRaw),
			attempts:     1,
			deleteResult: true,
		}
		parent := context.WithValue(context.Background(), workerTestCtxKey{}, "retry-cancel")
		ctx, cancel := context.WithCancel(parent)
		defer cancel()
		var returned atomic.Bool
		drv := &workerFakeDriver{}
		drv.reserveFn = func(context.Context, []string) (Reserved, error) {
			if returned.Swap(true) {
				return nil, nil
			}
			cancel()
			return reserved, nil
		}
		cfg := coreBaseConfig("core_dlq_retry_cancel")
		cfg.DLQ = "failed"
		q := newWorkerQueue(t, drv, cfg, nil, coreTunedJob{})
		count, err := q.RetryDeadLetters(ctx, 1)
		if err != nil || count != 1 {
			t.Fatalf("RetryDeadLetters = (%d, %v), want (1, nil)", count, err)
		}
		pushes, pushCtxErrs := drv.snapshotPushes()
		if len(pushes) != 1 || len(pushCtxErrs) != 1 || pushCtxErrs[0] != nil {
			t.Fatalf("pushes=%d ctxErrs=%v", len(pushes), pushCtxErrs)
		}
		deleteCalls, deleteErrs, values := reserved.deleteState()
		if deleteCalls != 1 || len(deleteErrs) != 1 || deleteErrs[0] != nil {
			t.Fatalf("delete calls=%d ctxErrs=%v", deleteCalls, deleteErrs)
		}
		if len(values) != 1 || values[0] != "retry-cancel" {
			t.Fatalf("delete ctx values = %v", values)
		}
	})
}

func TestHeartbeat(t *testing.T) {
	setHeartbeat := func(t *testing.T, d time.Duration) {
		t.Helper()
		old := heartbeatInterval
		heartbeatInterval = d
		t.Cleanup(func() { heartbeatInterval = old })
	}

	t.Run("renews lease while job runs", func(t *testing.T) {
		setHeartbeat(t, 2*time.Millisecond)
		release := make(chan struct{})
		key := registerWorkerHook(t, func(context.Context) error {
			<-release
			return nil
		})
		reserved := &workerFakeReserved{
			queue:        "default",
			payload:      workerTestPayload(t, "id-hb-ok", "coreHookJob", coreHookJob{Key: key}),
			attempts:     1,
			deleteResult: true,
			renewResult:  true,
		}
		cfg := coreBaseConfig("core_hb_renew")
		q := newWorkerQueueWithReserved(t, cfg.Driver, cfg, nil, reserved, coreHookJob{})

		done := make(chan struct {
			res Result
			err error
		}, 1)
		go func() {
			res, err := q.Worker().Work(context.Background())
			done <- struct {
				res Result
				err error
			}{res: res, err: err}
		}()

		deadline := time.Now().Add(time.Second)
		for {
			calls, _ := reserved.renewState()
			if calls >= 2 {
				break
			}
			if time.Now().After(deadline) {
				close(release)
				t.Fatal("heartbeat did not renew while job was running")
			}
			time.Sleep(time.Millisecond)
		}
		close(release)
		out := <-done
		if out.err != nil || out.res.Outcome != OutcomeSucceeded {
			t.Fatalf("Work res=%+v err=%v", out.res, out.err)
		}
		renewCalls, renewCtxErrs := reserved.renewState()
		if renewCalls < 2 {
			t.Fatalf("renew calls = %d, want >= 2", renewCalls)
		}
		for _, err := range renewCtxErrs {
			if err != nil {
				t.Fatalf("renew got canceled ctx: %v", renewCtxErrs)
			}
		}
		before := renewCalls
		time.Sleep(15 * time.Millisecond)
		after, _ := reserved.renewState()
		if after != before {
			t.Fatalf("renew calls grew after Work returned: %d -> %d", before, after)
		}
	})

	t.Run("stops renewing and logs warn when lease is lost", func(t *testing.T) {
		setHeartbeat(t, 2*time.Millisecond)
		var buf bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
		release := make(chan struct{})
		key := registerWorkerHook(t, func(context.Context) error {
			<-release
			return nil
		})
		reserved := &workerFakeReserved{
			queue:        "default",
			payload:      workerTestPayload(t, "id-hb-lost", "coreHookJob", coreHookJob{Key: key}),
			attempts:     1,
			deleteResult: true,
			renewResult:  false,
		}
		cfg := coreBaseConfig("core_hb_lost")
		q := newWorkerQueueWithReserved(t, cfg.Driver, cfg, logger, reserved, coreHookJob{})

		done := make(chan struct {
			res Result
			err error
		}, 1)
		go func() {
			res, err := q.Worker().Work(context.Background())
			done <- struct {
				res Result
				err error
			}{res: res, err: err}
		}()

		deadline := time.Now().Add(time.Second)
		for {
			calls, _ := reserved.renewState()
			if calls >= 1 {
				break
			}
			if time.Now().After(deadline) {
				close(release)
				t.Fatal("heartbeat did not call Renew")
			}
			time.Sleep(time.Millisecond)
		}
		time.Sleep(20 * time.Millisecond)
		renewCalls, _ := reserved.renewState()
		if renewCalls != 1 {
			close(release)
			t.Fatalf("renew calls after lost lease = %d, want 1", renewCalls)
		}
		close(release)
		out := <-done
		if out.err != nil || out.res.Outcome != OutcomeSucceeded {
			t.Fatalf("Work res=%+v err=%v", out.res, out.err)
		}
		if calls, _, _ := reserved.deleteState(); calls != 1 {
			t.Fatalf("delete calls = %d, want 1", calls)
		}
		records := parseLogRecords(t, buf.Bytes())
		rec := findLogRecord(records, "queue job lease lost")
		if rec == nil {
			t.Fatalf("missing heartbeat lease lost warn: %s", buf.String())
		}
		if rec["level"] != "WARN" || rec["component"] != "queue" ||
			rec["phase"] != "heartbeat" || rec["reason"] != "lease_lost" {
			t.Fatalf("heartbeat warn = %v", rec)
		}
	})

	t.Run("renew errors keep heartbeating", func(t *testing.T) {
		setHeartbeat(t, 2*time.Millisecond)
		var buf bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
		release := make(chan struct{})
		key := registerWorkerHook(t, func(context.Context) error {
			<-release
			return nil
		})
		sentinel := errors.New("renew boom")
		reserved := &workerFakeReserved{
			queue:        "default",
			payload:      workerTestPayload(t, "id-hb-err", "coreHookJob", coreHookJob{Key: key}),
			attempts:     1,
			deleteResult: true,
			renewErr:     sentinel,
		}
		cfg := coreBaseConfig("core_hb_err")
		q := newWorkerQueueWithReserved(t, cfg.Driver, cfg, logger, reserved, coreHookJob{})

		done := make(chan struct {
			res Result
			err error
		}, 1)
		go func() {
			res, err := q.Worker().Work(context.Background())
			done <- struct {
				res Result
				err error
			}{res: res, err: err}
		}()

		deadline := time.Now().Add(time.Second)
		for {
			calls, _ := reserved.renewState()
			if calls >= 2 {
				break
			}
			if time.Now().After(deadline) {
				close(release)
				t.Fatal("heartbeat stopped after Renew error")
			}
			time.Sleep(time.Millisecond)
		}
		close(release)
		out := <-done
		if out.err != nil || out.res.Outcome != OutcomeSucceeded {
			t.Fatalf("Work res=%+v err=%v", out.res, out.err)
		}
		records := parseLogRecords(t, buf.Bytes())
		rec := findLogRecord(records, "queue job heartbeat failed")
		if rec == nil {
			t.Fatalf("missing heartbeat error log: %s", buf.String())
		}
		if rec["level"] != "ERROR" || rec["component"] != "queue" || rec["phase"] != "heartbeat" {
			t.Fatalf("heartbeat error log = %v", rec)
		}
	})

	t.Run("lease lost on delete or release suppresses events", func(t *testing.T) {
		reserved := &workerFakeReserved{
			queue:        "default",
			payload:      workerTestPayload(t, "id-hb-del-false", "coreTunedJob", coreTunedJob{}),
			attempts:     1,
			deleteResult: false,
		}
		cfg := coreBaseConfig("core_hb_delete_false")
		q := newWorkerQueueWithReserved(t, cfg.Driver, cfg, nil, reserved, coreTunedJob{})
		var events []string
		q = q.
			OnSuccess(func(context.Context, JobSucceeded) { events = append(events, "success") }).
			OnFailure(func(context.Context, JobFailed) { events = append(events, "failure") }).
			OnRetry(func(context.Context, JobRetrying) { events = append(events, "retry") }).
			OnDeadLetter(func(context.Context, JobDeadLettered) { events = append(events, "dead_letter") })
		res, err := q.Worker().Work(context.Background())
		if err != nil || res.Outcome != OutcomeLeaseLost || !errors.Is(res.Err, ErrLeaseLost) {
			t.Fatalf("delete false res=%+v err=%v", res, err)
		}
		if len(events) != 0 {
			t.Fatalf("delete false events = %v, want none", events)
		}

		reserved2 := &workerFakeReserved{
			queue:         "default",
			payload:       workerTestPayload(t, "id-hb-rel-false", "coreTunedJob", coreTunedJob{Fail: true}),
			attempts:      1,
			deleteResult:  true,
			releaseResult: false,
		}
		cfg2 := coreBaseConfig("core_hb_release_false")
		cfg2.MaxAttempts = 3
		q2 := newWorkerQueueWithReserved(t, cfg2.Driver, cfg2, nil, reserved2, coreTunedJob{})
		var events2 []string
		q2 = q2.
			OnSuccess(func(context.Context, JobSucceeded) { events2 = append(events2, "success") }).
			OnFailure(func(context.Context, JobFailed) { events2 = append(events2, "failure") }).
			OnRetry(func(context.Context, JobRetrying) { events2 = append(events2, "retry") }).
			OnDeadLetter(func(context.Context, JobDeadLettered) { events2 = append(events2, "dead_letter") })
		res, err = q2.Worker().Work(context.Background())
		if err != nil || res.Outcome != OutcomeLeaseLost || !errors.Is(res.Err, ErrLeaseLost) {
			t.Fatalf("release false res=%+v err=%v", res, err)
		}
		if len(events2) != 1 || events2[0] != "failure" {
			t.Fatalf("release false events = %v, want [failure]", events2)
		}
	})

	t.Run("completion keeps in-flight renew context live", func(t *testing.T) {
		setHeartbeat(t, 2*time.Millisecond)
		release := make(chan struct{})
		key := registerWorkerHook(t, func(context.Context) error {
			<-release
			return nil
		})
		renewStarted := make(chan struct{}, 1)
		allowRenew := make(chan struct{})
		var renewCtxErr error
		reserved := &workerFakeReserved{
			queue:        "default",
			payload:      workerTestPayload(t, "id-hb-inflight", "coreHookJob", coreHookJob{Key: key}),
			attempts:     1,
			deleteResult: true,
			renewResult:  true,
			onRenew: func(ctx context.Context) {
				select {
				case renewStarted <- struct{}{}:
				default:
				}
				<-allowRenew
				renewCtxErr = ctx.Err()
			},
		}
		cfg := coreBaseConfig("core_hb_inflight")
		q := newWorkerQueueWithReserved(t, cfg.Driver, cfg, nil, reserved, coreHookJob{})

		done := make(chan struct {
			res Result
			err error
		}, 1)
		go func() {
			res, err := q.Worker().Work(context.Background())
			done <- struct {
				res Result
				err error
			}{res: res, err: err}
		}()

		select {
		case <-renewStarted:
		case <-time.After(time.Second):
			t.Fatal("heartbeat did not start Renew")
		}
		close(release)
		time.Sleep(10 * time.Millisecond)
		close(allowRenew)

		out := <-done
		if out.err != nil || out.res.Outcome != OutcomeSucceeded {
			t.Fatalf("Work res=%+v err=%v", out.res, out.err)
		}
		if renewCtxErr != nil {
			t.Fatalf("in-flight Renew received canceled ctx: %v", renewCtxErr)
		}
		_, renewCtxErrs := reserved.renewState()
		if len(renewCtxErrs) == 0 {
			t.Fatal("expected at least one Renew call")
		}
		for _, err := range renewCtxErrs {
			if err != nil {
				t.Fatalf("recorded renew ctx errors = %v", renewCtxErrs)
			}
		}
	})
}
