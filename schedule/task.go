package schedule

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/yekern/gin-simple-framework/queue"
)

const (
	secondField = iota
	minuteField
	hourField
	dayField
	monthField
	weekdayField
)

const (
	skipReasonCron        = "cron"
	skipReasonEnvironment = "environment"
	skipReasonWindow      = "window"
	skipReasonWhen        = "when"
	skipReasonSkip        = "skip"
)

var taskNamePattern = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

type taskKind int

const (
	kindCall taskKind = iota
	kindJob
	kindExec
)

func (k taskKind) String() string {
	switch k {
	case kindCall:
		return "call"
	case kindJob:
		return "job"
	case kindExec:
		return "exec"
	default:
		return "unknown"
	}
}

// TaskInfo is a snapshot of a task's effective definition.
type TaskInfo struct {
	Name         string
	Kind         string
	Expression   string
	Timezone     string
	Timeout      time.Duration
	Mode         string
	Command      string
	Args         []string
	Queue        string
	Environments []string
}

// Result describes the outcome of running one task.
type Result struct {
	Task      TaskInfo
	StartedAt time.Time
	Duration  time.Duration
	Err       error
}

// Succeeded reports whether the task finished without an error.
func (r Result) Succeeded() bool {
	return r.Err == nil
}

type hook struct {
	when func(succeeded bool) bool
	run  func(ctx context.Context, result Result) error
}

type window struct {
	start, end int
	inside     bool
}

func (w window) admits(at time.Time) bool {
	minute := at.Hour()*60 + at.Minute()
	within := minute >= w.start && minute <= w.end
	if w.start > w.end {
		within = minute >= w.start || minute <= w.end
	}
	return within == w.inside
}

// Task is one scheduled task. Configuration methods return the same *Task so
// calls can be chained during setup.
type Task struct {
	kind         taskKind
	defaultName  string
	nameOverride string
	named        bool

	callFn  func(context.Context) error
	job     any
	program string
	args    []string
	queue   string

	fields   [6]string
	problems []error

	windows      []window
	environments []string
	when         []func(context.Context) (bool, error)
	skip         []func(context.Context) (bool, error)

	timezone   string
	timeout    time.Duration
	overlapSet bool
	overlapTTL time.Duration
	syncMode   bool

	before []func(context.Context) error
	after  []hook
}

func newTask(kind taskKind, defaultName string) *Task {
	return &Task{
		kind:        kind,
		defaultName: defaultName,
		fields:      [6]string{"0", "*", "*", "*", "*", "*"},
	}
}

func (t *Task) addProblem(err error) *Task {
	t.problems = append(t.problems, err)
	return t
}

func (t *Task) setField(index int, value string) *Task {
	t.fields[index] = value
	return t
}

func (t *Task) taskName() string {
	if t.named {
		return t.nameOverride
	}
	return t.defaultName
}

func (t *Task) expression() string {
	return strings.Join(t.fields[:], " ")
}

// Name overrides the task name used in logs and lock keys.
func (t *Task) Name(name string) *Task {
	t.nameOverride = name
	t.named = true
	return t
}

// Cron replaces the task's cron expression. A six-field expression starts with
// seconds (second minute hour day month weekday); a five-field expression is
// accepted for compatibility and runs at second 0 of the matched minute.
func (t *Task) Cron(expr string) *Task {
	fields, err := splitCronFields(expr)
	if err != nil {
		return t.addProblem(err)
	}
	copy(t.fields[:], fields)
	return t
}

// EverySecond runs the task every second.
func (t *Task) EverySecond() *Task { return t.setField(secondField, "*") }

// EverySeconds runs the task at every second divisible by n (1-59) within the
// minute, e.g. EverySeconds(5) runs at seconds 0, 5, 10, ..., 55.
func (t *Task) EverySeconds(n int) *Task {
	if n < 1 || n > 59 {
		return t.addProblem(fmt.Errorf("second step must be from 1 to 59, got %d", n))
	}
	return t.setField(secondField, "*/"+strconv.Itoa(n))
}

// EveryMinute runs the task every minute at second 0.
func (t *Task) EveryMinute() *Task {
	return t.setField(secondField, "0").setField(minuteField, "*")
}

// EveryFiveMinutes runs the task every five minutes at second 0.
func (t *Task) EveryFiveMinutes() *Task {
	return t.setField(secondField, "0").setField(minuteField, "*/5")
}

// EveryTenMinutes runs the task every ten minutes at second 0.
func (t *Task) EveryTenMinutes() *Task {
	return t.setField(secondField, "0").setField(minuteField, "*/10")
}

// EveryFifteenMinutes runs the task every fifteen minutes at second 0.
func (t *Task) EveryFifteenMinutes() *Task {
	return t.setField(secondField, "0").setField(minuteField, "*/15")
}

// EveryThirtyMinutes runs the task every thirty minutes at second 0.
func (t *Task) EveryThirtyMinutes() *Task {
	return t.setField(secondField, "0").setField(minuteField, "*/30")
}

// Hourly runs the task at the start of every hour.
func (t *Task) Hourly() *Task { return t.HourlyAt(0) }

// HourlyAt runs the task every hour at the given minute (0-59) and second 0.
func (t *Task) HourlyAt(minute int) *Task {
	return t.setField(secondField, "0").setField(minuteField, strconv.Itoa(minute)).setField(hourField, "*")
}

// Daily runs the task every day at 00:00.
func (t *Task) Daily() *Task { return t.At("00:00") }

// DailyAt runs the task every day at HH:MM.
func (t *Task) DailyAt(at string) *Task { return t.At(at) }

// At sets the hour and minute (and second 0) while preserving the day, month
// and weekday fields.
func (t *Task) At(at string) *Task {
	minutes, err := parseTimeOfDay(at)
	if err != nil {
		return t.addProblem(err)
	}
	return t.setField(secondField, "0").
		setField(minuteField, strconv.Itoa(minutes%60)).
		setField(hourField, strconv.Itoa(minutes/60))
}

// Days restricts the task to the given weekdays (0-6).
func (t *Task) Days(days ...time.Weekday) *Task {
	if len(days) == 0 {
		return t.setField(weekdayField, "*")
	}
	values := make([]string, len(days))
	for i, day := range days {
		if int(day) < 0 || int(day) > 6 {
			return t.addProblem(fmt.Errorf("day of week must be from 0 to 6, got %d", int(day)))
		}
		values[i] = strconv.Itoa(int(day))
	}
	return t.setField(weekdayField, strings.Join(values, ","))
}

// Weekdays restricts the task to Monday through Friday.
func (t *Task) Weekdays() *Task { return t.setField(weekdayField, "1-5") }

// Weekends restricts the task to Saturday and Sunday.
func (t *Task) Weekends() *Task { return t.setField(weekdayField, "0,6") }

// WeeklyOn runs the task every week on day at HH:MM.
func (t *Task) WeeklyOn(day time.Weekday, at string) *Task {
	return t.Days(day).At(at)
}

// MonthlyOn runs the task monthly on day (1-31) at HH:MM.
func (t *Task) MonthlyOn(day int, at string) *Task {
	return t.setField(dayField, strconv.Itoa(day)).At(at)
}

// Between restricts the task to the inclusive time window start-end (HH:MM).
func (t *Task) Between(start, end string) *Task {
	return t.window(start, end, true)
}

// UnlessBetween skips the task inside the inclusive time window start-end (HH:MM).
func (t *Task) UnlessBetween(start, end string) *Task {
	return t.window(start, end, false)
}

func (t *Task) window(start, end string, inside bool) *Task {
	from, err := parseTimeOfDay(start)
	if err != nil {
		return t.addProblem(err)
	}
	to, err := parseTimeOfDay(end)
	if err != nil {
		return t.addProblem(err)
	}
	t.windows = append(t.windows, window{start: from, end: to, inside: inside})
	return t
}

// Environments restricts the task to the given APP_ENV values.
func (t *Task) Environments(env ...string) *Task {
	t.environments = append([]string(nil), env...)
	return t
}

// When adds a condition that must return true for the task to run.
func (t *Task) When(fn func(ctx context.Context) (bool, error)) *Task {
	t.when = append(t.when, fn)
	return t
}

// Skip adds a condition that skips the task when it returns true.
func (t *Task) Skip(fn func(ctx context.Context) (bool, error)) *Task {
	t.skip = append(t.skip, fn)
	return t
}

// Timezone overrides the schedule's global timezone for this task.
func (t *Task) Timezone(name string) *Task {
	t.timezone = name
	return t
}

// Timeout overrides Config.Timeout when d > 0; 0 uses Config.Timeout.
func (t *Task) Timeout(d time.Duration) *Task {
	t.timeout = d
	return t
}

// OnQueue overrides the target queue for a Job task.
func (t *Task) OnQueue(name string) *Task {
	t.queue = name
	return t
}

// WithoutOverlapping prevents overlapping runs with a 24-hour lock TTL.
func (t *Task) WithoutOverlapping() *Task {
	return t.WithoutOverlappingFor(defaultOverlapTTL)
}

// WithoutOverlappingFor prevents overlapping runs with the given lock TTL.
func (t *Task) WithoutOverlappingFor(d time.Duration) *Task {
	t.overlapSet = true
	t.overlapTTL = d
	return t
}

// Async runs the task concurrently with other due tasks (the default).
func (t *Task) Async() *Task {
	t.syncMode = false
	return t
}

// Sync runs the task in the Run goroutine, blocking later task starts.
func (t *Task) Sync() *Task {
	t.syncMode = true
	return t
}

// Before registers a hook that runs before the task body.
func (t *Task) Before(fn func(ctx context.Context) error) *Task {
	t.before = append(t.before, fn)
	return t
}

// After registers a hook that runs after the task regardless of outcome.
func (t *Task) After(fn func(ctx context.Context, result Result) error) *Task {
	t.after = append(t.after, hook{when: func(bool) bool { return true }, run: fn})
	return t
}

// OnSuccess registers a hook that runs after a successful task.
func (t *Task) OnSuccess(fn func(ctx context.Context, result Result) error) *Task {
	t.after = append(t.after, hook{when: func(succeeded bool) bool { return succeeded }, run: fn})
	return t
}

// OnFailure registers a hook that runs after a failed task.
func (t *Task) OnFailure(fn func(ctx context.Context, result Result) error) *Task {
	t.after = append(t.after, hook{when: func(succeeded bool) bool { return !succeeded }, run: fn})
	return t
}

func (t *Task) effectiveTimezone(defaultTimezone string) string {
	name := t.timezone
	if name == "" {
		name = defaultTimezone
	}
	return normalizeTimezone(name)
}

func (t *Task) location(defaultTimezone string) (*time.Location, error) {
	return time.LoadLocation(t.effectiveTimezone(defaultTimezone))
}

func (t *Task) effectiveTimeout(configTimeout time.Duration) time.Duration {
	if t.timeout > 0 {
		return t.timeout
	}
	return configTimeout
}

func (t *Task) effectiveQueue() string {
	if t.queue != "" {
		return t.queue
	}
	return jobQueueName(t.job)
}

func (t *Task) info(cfg Config) TaskInfo {
	mode := "async"
	if t.syncMode {
		mode = "sync"
	}
	info := TaskInfo{
		Name:         t.taskName(),
		Kind:         t.kind.String(),
		Expression:   t.expression(),
		Timezone:     t.effectiveTimezone(cfg.Timezone),
		Timeout:      t.effectiveTimeout(cfg.Timeout),
		Mode:         mode,
		Environments: append([]string(nil), t.environments...),
	}
	switch t.kind {
	case kindExec:
		info.Command = t.program
		info.Args = append([]string(nil), t.args...)
	case kindJob:
		info.Queue = t.effectiveQueue()
	}
	return info
}

// evaluate checks the task's constraints for now. It returns an empty reason
// when the task should run, a skip reason when it should be skipped without
// failure, or an error when a condition check failed.
func (t *Task) evaluate(ctx context.Context, now time.Time, cfg Config) (string, error) {
	loc, err := t.location(cfg.Timezone)
	if err != nil {
		return "", fmt.Errorf("schedule: task %q: invalid timezone: %w", t.taskName(), err)
	}
	expr, err := parseCron(t.expression())
	if err != nil {
		return "", fmt.Errorf("schedule: task %q: %w", t.taskName(), err)
	}
	local := now.In(loc)
	if !expr.matches(local) {
		return skipReasonCron, nil
	}

	environment := cfg.Environment
	if environment == "" {
		environment = defaultEnvironment
	}
	if !t.matchesEnvironment(environment) {
		return skipReasonEnvironment, nil
	}
	for _, w := range t.windows {
		if !w.admits(local) {
			return skipReasonWindow, nil
		}
	}
	for _, fn := range t.when {
		ok, err := fn(ctx)
		if err != nil {
			return "", err
		}
		if !ok {
			return skipReasonWhen, nil
		}
	}
	for _, fn := range t.skip {
		ok, err := fn(ctx)
		if err != nil {
			return "", err
		}
		if ok {
			return skipReasonSkip, nil
		}
	}
	return "", nil
}

func (t *Task) matchesEnvironment(environment string) bool {
	if len(t.environments) == 0 {
		return true
	}
	for _, env := range t.environments {
		if env == environment {
			return true
		}
	}
	return false
}

func (t *Task) validate(cfg Config) []error {
	errs := append([]error(nil), t.problems...)

	name := t.taskName()
	if name == "" {
		errs = append(errs, errors.New("task name must not be empty"))
	} else if !taskNamePattern.MatchString(name) {
		errs = append(errs, fmt.Errorf("invalid task name %q: must match [A-Za-z0-9._-]+", name))
	}

	if _, err := parseCron(t.expression()); err != nil {
		errs = append(errs, err)
	}
	timezone := t.effectiveTimezone(cfg.Timezone)
	if _, err := time.LoadLocation(timezone); err != nil {
		errs = append(errs, fmt.Errorf("invalid timezone %q: %w", timezone, err))
	}
	if t.timeout < 0 {
		errs = append(errs, fmt.Errorf("timeout must not be negative, got %s", t.timeout))
	}

	switch t.kind {
	case kindCall:
		if t.callFn == nil {
			errs = append(errs, errors.New("call function must not be nil"))
		}
	case kindExec:
		if t.program == "" {
			errs = append(errs, errors.New("exec program must not be empty"))
		}
	case kindJob:
		if cfg.Queue == nil {
			errs = append(errs, errors.New("job task requires Config.Queue"))
		}
		if _, err := jobIdentity(t.job); err != nil {
			errs = append(errs, err)
		}
	}

	if t.kind != kindJob && t.queue != "" {
		errs = append(errs, errors.New("OnQueue only applies to Job tasks"))
	}
	if t.overlapSet {
		if t.overlapTTL <= 0 {
			errs = append(errs, fmt.Errorf("WithoutOverlappingFor duration must be positive, got %s", t.overlapTTL))
		}
		if cfg.Locker == nil {
			errs = append(errs, errors.New("WithoutOverlapping requires Config.Locker"))
		}
	}
	return errs
}

func jobIdentity(job any) (string, error) {
	if job == nil {
		return "", errors.New("job must not be nil")
	}
	typ := reflect.TypeOf(job)
	if typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	if typ.Kind() != reflect.Struct {
		return "", fmt.Errorf("job %T must be a struct or pointer to struct", job)
	}
	zero := reflect.New(typ).Interface()
	if _, ok := zero.(queue.Handler); !ok {
		return "", fmt.Errorf("job %s must implement queue.Handler", typ)
	}
	name := typ.Name()
	if named, ok := zero.(queue.Named); ok {
		name = named.JobName()
	}
	return strings.TrimSpace(name), nil
}

func jobQueueName(job any) string {
	if job == nil {
		return ""
	}
	typ := reflect.TypeOf(job)
	if typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	if typ.Kind() != reflect.Struct {
		return ""
	}
	zero := reflect.New(typ).Interface()
	if optioned, ok := zero.(queue.Optioned); ok {
		return strings.TrimSpace(optioned.JobOptions().Queue)
	}
	return ""
}

func parseTimeOfDay(text string) (int, error) {
	if len(text) != 5 || text[2] != ':' {
		return 0, fmt.Errorf("time %q must use HH:MM format", text)
	}
	hour, hourErr := strconv.Atoi(text[:2])
	minute, minuteErr := strconv.Atoi(text[3:])
	if hourErr != nil || minuteErr != nil || hour < 0 || hour > 23 || minute < 0 || minute > 59 {
		return 0, fmt.Errorf("time %q must be between 00:00 and 23:59", text)
	}
	return hour*60 + minute, nil
}
