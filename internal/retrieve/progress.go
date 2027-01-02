package retrieve

import (
	"math"
	"sync"
	"time"
)

// Phase names.
const (
	PhaseLocate     = "locate"
	PhaseHeaders    = "headers"
	PhaseFull       = "full"
	PhaseComments   = "comments"
	PhaseModeration = "moderation"
	PhaseIndex      = "index"
)

// Phase states.
const (
	StateWait    = "wait"
	StateRun     = "run"
	StateDone    = "done"
	StateSkipped = "skipped"
	StateFailed  = "failed"
)

// Job kinds.
const (
	KindInitial  = "initial"
	KindUpdate   = "update"
	KindNew      = "new"      // only new spots, between two updates
	KindComments = "comments" // only new comments, on request
	KindBackfill = "backfill"
	KindCleanup  = "cleanup"
)

// Job statuses.
const (
	StatusQueued    = "queued"
	StatusRunning   = "running"
	StatusCompleted = "completed"
	StatusFailed    = "failed"
	StatusCancelled = "cancelled"
)

// Phase is the progress of one phase. Done and Total count articles for
// overview phases (from the article range the server reports) and items for
// the others; Total 0 means the total is not known.
type Phase struct {
	Name  string `json:"name"`
	State string `json:"state"`
	Done  int64  `json:"done"`
	Total int64  `json:"total"`
	Unit  string `json:"unit"`  // articles | spots | comments
	Found int64  `json:"found"` // spots, comments or reports found so far
	Step  string `json:"step,omitempty"`
}

// LogLine is a log entry. Key is translated by the frontend.
type LogLine struct {
	At   int64          `json:"at"`
	Key  string         `json:"key"`
	Args map[string]any `json:"args,omitempty"`
}

// Progress is the state of a job, stored in jobs.progress and sent to the
// browser.
type Progress struct {
	JobID      int64     `json:"job_id"`
	Kind       string    `json:"kind"`
	Status     string    `json:"status"`
	Trigger    string    `json:"trigger"`
	Phases     []Phase   `json:"phases"`
	Current    int       `json:"current"`
	Spots      int64     `json:"spots"`    // new spots in this job
	Full       int64     `json:"full"`     // full spots fetched
	Comments   int64     `json:"comments"` // new comments
	Reports    int64     `json:"reports"`
	Removed    int64     `json:"removed"`       // spots removed by moderation
	Rate       float64   `json:"rate"`          // per second in the current phase; 0 = not known yet
	ETA        int64     `json:"eta"`           // seconds; 0 = not known (yet)
	Percent    float64   `json:"percent"`       // overall; -1 = not known yet
	Checkpoint int64     `json:"checkpoint"`    // last saved article of the current group
	Group      string    `json:"group"`         // group of the current phase
	StartStamp int64     `json:"start_stamp"`   // date the retrieve starts at
	StartArt   int64     `json:"start_article"` // first article of the spots group
	Target     int64     `json:"target"`        // backfill: date it goes back to
	StartedAt  int64     `json:"started_at"`
	UpdatedAt  int64     `json:"updated_at"`
	FinishedAt int64     `json:"finished_at"`
	Error      string    `json:"error"`
	ErrorCode  string    `json:"error_code"`
	Log        []LogLine `json:"log"`
}

var phaseWeights = map[string]map[string]float64{
	KindInitial:  {PhaseLocate: .02, PhaseHeaders: .38, PhaseFull: .42, PhaseComments: .10, PhaseModeration: .03, PhaseIndex: .05},
	KindUpdate:   {PhaseHeaders: .30, PhaseFull: .40, PhaseComments: .25, PhaseModeration: .05},
	KindNew:      {PhaseHeaders: .40, PhaseFull: .60},
	KindComments: {PhaseComments: 1},
	KindBackfill: {PhaseLocate: .02, PhaseHeaders: .45, PhaseFull: .38, PhaseComments: .15},
}

func phasesFor(kind string) []Phase {
	var names []string
	switch kind {
	case KindInitial:
		names = []string{PhaseLocate, PhaseHeaders, PhaseFull, PhaseComments, PhaseModeration, PhaseIndex}
	case KindUpdate:
		names = []string{PhaseHeaders, PhaseFull, PhaseComments, PhaseModeration}
	case KindNew:
		names = []string{PhaseHeaders, PhaseFull}
	case KindComments:
		names = []string{PhaseComments}
	case KindBackfill:
		names = []string{PhaseLocate, PhaseHeaders, PhaseFull, PhaseComments}
	default:
		names = []string{}
	}
	out := make([]Phase, len(names))
	for i, n := range names {
		out[i] = Phase{Name: n, State: StateWait}
		switch n {
		case PhaseHeaders, PhaseModeration:
			out[i].Unit = "articles"
		case PhaseFull:
			out[i].Unit = "spots"
		case PhaseComments:
			out[i].Unit = "articles"
		}
	}
	return out
}

// tracker updates a Progress safely and derives rate, ETA and percentage
// from the real counters.
type tracker struct {
	mu      sync.Mutex
	p       Progress
	samples []sample
	phaseT0 time.Time
	dirty   bool
	now     func() time.Time
}

type sample struct {
	t    time.Time
	done int64
}

func newTracker(p Progress, now func() time.Time) *tracker {
	if now == nil {
		now = time.Now
	}
	return &tracker{p: p, now: now}
}

func (t *tracker) snapshot() Progress {
	t.mu.Lock()
	defer t.mu.Unlock()
	p := t.p
	p.Phases = append([]Phase(nil), t.p.Phases...)
	p.Log = append([]LogLine(nil), t.p.Log...)
	return p
}

func (t *tracker) update(fn func(p *Progress)) {
	t.mu.Lock()
	fn(&t.p)
	t.p.UpdatedAt = t.now().Unix()
	t.derive()
	t.dirty = true
	t.mu.Unlock()
}

func (t *tracker) log(key string, args map[string]any) {
	t.update(func(p *Progress) {
		p.Log = append([]LogLine{{At: t.now().Unix(), Key: key, Args: args}}, p.Log...)
		if len(p.Log) > 40 {
			p.Log = p.Log[:40]
		}
	})
}

func (t *tracker) phaseIndex(name string) int {
	for i, ph := range t.p.Phases {
		if ph.Name == name {
			return i
		}
	}
	return -1
}

// startPhase marks a phase as running.
func (t *tracker) startPhase(name string, total int64, group string) {
	t.update(func(p *Progress) {
		i := t.phaseIndex(name)
		if i < 0 {
			return
		}
		p.Current = i
		p.Phases[i].State = StateRun
		p.Phases[i].Total = total
		p.Phases[i].Done = 0
		p.Group = group
		t.samples = nil
		t.phaseT0 = t.now()
	})
}

// setTotal changes the total of the running phase (for example when the
// comments phase moves on to fetching bodies).
func (t *tracker) setStep(name, step, unit string, total int64) {
	t.update(func(p *Progress) {
		if i := t.phaseIndex(name); i >= 0 {
			p.Phases[i].Step = step
			p.Phases[i].Unit = unit
			p.Phases[i].Total = total
			p.Phases[i].Done = 0
			t.samples = nil
			t.phaseT0 = t.now()
		}
	})
}

func (t *tracker) endPhase(name, state string) {
	t.update(func(p *Progress) {
		if i := t.phaseIndex(name); i >= 0 {
			p.Phases[i].State = state
			if state == StateDone && p.Phases[i].Total > 0 {
				p.Phases[i].Done = p.Phases[i].Total
			}
			p.Rate, p.ETA = 0, 0
		}
	})
}

// seed sets what a phase had already done before this job, so the first
// retrieve shows its whole range after a resume. found < 0 keeps the count.
func (t *tracker) seed(name string, done, total, found int64) {
	t.update(func(p *Progress) {
		i := t.phaseIndex(name)
		if i < 0 {
			return
		}
		if done < 0 {
			done = 0
		}
		if total < done {
			total = done
		}
		p.Phases[i].Done, p.Phases[i].Total = done, total
		if found >= 0 {
			p.Phases[i].Found = found
		}
	})
}

// advance adds work done in a phase.
func (t *tracker) advance(name string, done, found int64) {
	t.update(func(p *Progress) {
		i := t.phaseIndex(name)
		if i < 0 {
			return
		}
		p.Phases[i].Done += done
		if p.Phases[i].Total > 0 && p.Phases[i].Done > p.Phases[i].Total {
			p.Phases[i].Done = p.Phases[i].Total
		}
		p.Phases[i].Found += found
		now := t.now()
		t.samples = append(t.samples, sample{now, p.Phases[i].Done})
		// Keep about a minute of samples.
		for len(t.samples) > 2 && now.Sub(t.samples[0].t) > 60*time.Second {
			t.samples = t.samples[1:]
		}
	})
}

// derive computes rate, ETA and the overall percentage. Called with mu held.
func (t *tracker) derive() {
	p := &t.p
	// Overall percentage from the real fractions of each phase.
	w := phaseWeights[p.Kind]
	if len(w) > 0 && len(p.Phases) > 0 {
		var sum float64
		known := true
		for _, ph := range p.Phases {
			switch ph.State {
			case StateDone, StateSkipped:
				sum += w[ph.Name]
			case StateRun, StateFailed:
				if ph.Total > 0 {
					frac := float64(ph.Done) / float64(ph.Total)
					// The comments phase has two steps of about equal weight.
					switch ph.Step {
					case "overview":
						frac *= .5
					case "bodies":
						frac = .5 + .5*frac
					}
					sum += w[ph.Name] * frac
				} else if ph.Step == "bodies" {
					sum += w[ph.Name] * .5
				} else if ph.Name == PhaseLocate {
					known = false
				}
			}
		}
		if known {
			p.Percent = math.Floor(sum*1000) / 10
		} else {
			p.Percent = -1
		}
	} else {
		p.Percent = -1
	}

	// Rate over the last samples; ETA only when the rate is stable.
	p.Rate, p.ETA = 0, 0
	if p.Current < 0 || p.Current >= len(p.Phases) || len(t.samples) < 3 {
		return
	}
	first, last := t.samples[0], t.samples[len(t.samples)-1]
	dt := last.t.Sub(first.t).Seconds()
	if dt < 5 {
		return
	}
	rate := float64(last.done-first.done) / dt
	if rate <= 0 {
		return
	}
	p.Rate = math.Round(rate)
	ph := p.Phases[p.Current]
	if ph.Total <= 0 || t.now().Sub(t.phaseT0) < 20*time.Second || float64(ph.Done)/float64(ph.Total) < 0.03 {
		return
	}
	// Stability: the rate of the first and second half of the window may
	// differ at most 30%.
	mid := t.samples[len(t.samples)/2]
	d1, d2 := mid.t.Sub(first.t).Seconds(), last.t.Sub(mid.t).Seconds()
	if d1 <= 0 || d2 <= 0 {
		return
	}
	r1, r2 := float64(mid.done-first.done)/d1, float64(last.done-mid.done)/d2
	if r1 <= 0 || r2 <= 0 || math.Abs(r1-r2)/math.Max(r1, r2) > 0.3 {
		return
	}
	p.ETA = int64(float64(ph.Total-ph.Done) / rate)
}

func (t *tracker) takeDirty() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	d := t.dirty
	t.dirty = false
	return d
}
