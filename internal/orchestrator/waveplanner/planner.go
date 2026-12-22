package waveplanner

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	// SchemaVersion is the frozen wave-plan.v1 artifact schema version.
	SchemaVersion = "wave-plan.v1"
	// ReasonMappingNotReady is emitted for VMs without READY profile mapping readiness.
	ReasonMappingNotReady = "mapping_not_ready"
	// StageProfileMapping is the responsible stage for unready VMs.
	StageProfileMapping = "PROFILE_MAPPING"
)

var (
	// ErrNoVMsSelected is returned when no VMs are provided to the wave planner.
	ErrNoVMsSelected = errors.New("no selected VMs provided for wave planning")
	// ErrPlanRevisionLocked is returned when attempting to move an in-flight VM whose wave is not paused.
	ErrPlanRevisionLocked = errors.New("plan_revision_locked: pause active wave before revising in-flight VMs")
)

// MigrationWindow defines an optional operator migration window for wave assignment.
type MigrationWindow struct {
	Name   string     `json:"name"`
	Start  *time.Time `json:"window_start,omitempty"`
	End    *time.Time `json:"window_end,omitempty"`
	MaxVMs int        `json:"max_vms,omitempty"`
}

// DependencyEdge links two VMs that must migrate together in the same wave.
type DependencyEdge struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// VMInput captures one selected VM's readiness and execution state for deterministic wave planning.
type VMInput struct {
	SourceVMID       string `json:"source_vm_id"`
	MappingReadiness string `json:"mapping_readiness"`
	CurrentReadiness string `json:"current_readiness,omitempty"`
	LifecycleState   string `json:"lifecycle_state,omitempty"`
	RsyncStatus      string `json:"rsync_status,omitempty"`
}

// PlanRequest is the deterministic input to Plan.
type PlanRequest struct {
	ProjectID        string            `json:"project_id"`
	MigrationPath    string            `json:"migration_path"`
	PlanVersion      int               `json:"plan_version"`
	Concurrency      int               `json:"concurrency"`
	VMs              []VMInput         `json:"vms"`
	Dependencies     []DependencyEdge  `json:"dependencies,omitempty"`
	Priority         map[string]int    `json:"priority,omitempty"`
	MigrationWindows []MigrationWindow `json:"migration_windows,omitempty"`
	MaxVMsPerWave    int               `json:"max_vms_per_wave,omitempty"`
}

// ReviseRequest is the deterministic input to Revise.
type ReviseRequest struct {
	PlanRequest
	PriorPlan       WavePlanDoc       `json:"prior_plan"`
	PriorWaveStates map[string]string `json:"prior_wave_states,omitempty"`
}

// WavePlanDoc is the frozen wave-plan.v1 artifact payload.
type WavePlanDoc struct {
	SchemaVersion string        `json:"schema_version"`
	PlanID        string        `json:"plan_id"`
	ProjectID     string        `json:"project_id"`
	PlanVersion   int           `json:"plan_version"`
	MigrationPath string        `json:"migration_path"`
	Concurrency   int           `json:"concurrency"`
	Waves         []PlannedWave `json:"waves"`
	BlockedVMs    []BlockedVM   `json:"blocked_vms"`
}

// PlannedWave describes one wave in wave-plan.v1.
type PlannedWave struct {
	WaveID           string     `json:"wave_id"`
	Name             string     `json:"name"`
	Sequence         int        `json:"sequence"`
	WindowStart      *time.Time `json:"window_start,omitempty"`
	WindowEnd        *time.Time `json:"window_end,omitempty"`
	Concurrency      int        `json:"concurrency"`
	VMIDs            []string   `json:"vm_ids"`
	LockedVMIDs      []string   `json:"locked_vm_ids,omitempty"`
	DependsOnWaveIDs []string   `json:"depends_on_wave_ids"`
}

// BlockedVM records a selected VM excluded from waves because its Profile Mapping readiness is not READY.
type BlockedVM struct {
	SourceVMID       string `json:"source_vm_id"`
	Reason           string `json:"reason"`
	ResponsibleStage string `json:"responsible_stage"`
}

type vmGroup struct {
	vms      []string
	priority int
}

// Plan deterministically builds a wave-plan.v1 document from Profile Mapping readiness,
// Discovery dependencies, operator priorities, and migration windows.
func Plan(req PlanRequest) (WavePlanDoc, error) {
	if len(req.VMs) == 0 {
		return WavePlanDoc{}, ErrNoVMsSelected
	}
	concurrency := clampConcurrency(req.Concurrency)
	version := req.PlanVersion
	if version < 1 {
		version = 1
	}

	sortedVMs := append([]VMInput(nil), req.VMs...)
	sort.Slice(sortedVMs, func(i, j int) bool {
		return sortedVMs[i].SourceVMID < sortedVMs[j].SourceVMID
	})

	readySet := make(map[string]struct{}, len(sortedVMs))
	var readyIDs []string
	blocked := make([]BlockedVM, 0)
	for _, vm := range sortedVMs {
		if strings.EqualFold(strings.TrimSpace(vm.MappingReadiness), "READY") {
			readySet[vm.SourceVMID] = struct{}{}
			readyIDs = append(readyIDs, vm.SourceVMID)
		} else {
			blocked = append(blocked, BlockedVM{
				SourceVMID:       vm.SourceVMID,
				Reason:           ReasonMappingNotReady,
				ResponsibleStage: StageProfileMapping,
			})
		}
	}

	groups := buildGroups(readyIDs, req.Dependencies, req.Priority)
	waves := assignGroupsToWaves(groups, req.MigrationWindows, req.MaxVMsPerWave, concurrency)

	return WavePlanDoc{
		SchemaVersion: SchemaVersion,
		PlanID:        uuid.NewString(),
		ProjectID:     req.ProjectID,
		PlanVersion:   version,
		MigrationPath: req.MigrationPath,
		Concurrency:   concurrency,
		Waves:         waves,
		BlockedVMs:    blocked,
	}, nil
}

// Revise builds the next wave-plan.v1 revision while preserving completed (READY) VMs
// as LOCKED_COMPLETED on their original waves and rejecting moves of in-flight VMs
// whose wave is not paused.
func Revise(req ReviseRequest) (WavePlanDoc, error) {
	if len(req.VMs) == 0 {
		return WavePlanDoc{}, ErrNoVMsSelected
	}
	concurrency := clampConcurrency(req.Concurrency)
	version := req.PlanVersion
	if version <= req.PriorPlan.PlanVersion {
		version = req.PriorPlan.PlanVersion + 1
	}

	vmByID := make(map[string]VMInput, len(req.VMs))
	for _, vm := range req.VMs {
		vmByID[vm.SourceVMID] = vm
	}

	// Track which wave each VM belonged to in the prior plan.
	priorWaveByVM := make(map[string]PlannedWave)
	for _, pw := range req.PriorPlan.Waves {
		for _, id := range pw.VMIDs {
			priorWaveByVM[id] = pw
		}
	}

	// Check for in-flight VMs in non-paused RUNNING waves.
	for id, vm := range vmByID {
		if isInFlight(vm) {
			if pw, ok := priorWaveByVM[id]; ok {
				if strings.EqualFold(req.PriorWaveStates[pw.WaveID], "RUNNING") {
					return WavePlanDoc{}, ErrPlanRevisionLocked
				}
			}
		}
	}

	// Partition VMs into completed (locked on their original wave), unready (blocked), and movable ready VMs.
	lockedBySeq := make(map[int][]string)
	priorBySeq := make(map[int]PlannedWave)
	for _, pw := range req.PriorPlan.Waves {
		priorBySeq[pw.Sequence] = pw
	}

	sortedVMs := append([]VMInput(nil), req.VMs...)
	sort.Slice(sortedVMs, func(i, j int) bool {
		return sortedVMs[i].SourceVMID < sortedVMs[j].SourceVMID
	})

	blocked := make([]BlockedVM, 0)
	var movableIDs []string
	for _, vm := range sortedVMs {
		if strings.EqualFold(vm.CurrentReadiness, "READY") {
			if pw, ok := priorWaveByVM[vm.SourceVMID]; ok {
				lockedBySeq[pw.Sequence] = append(lockedBySeq[pw.Sequence], vm.SourceVMID)
				continue
			}
		}
		if !strings.EqualFold(strings.TrimSpace(vm.MappingReadiness), "READY") {
			blocked = append(blocked, BlockedVM{
				SourceVMID:       vm.SourceVMID,
				Reason:           ReasonMappingNotReady,
				ResponsibleStage: StageProfileMapping,
			})
			continue
		}
		movableIDs = append(movableIDs, vm.SourceVMID)
	}

	// Preserve original waves that hold locked completed VMs, then append replanned waves for movable VMs.
	var waves []PlannedWave
	lockedSeqs := make([]int, 0, len(lockedBySeq))
	for seq := range lockedBySeq {
		lockedSeqs = append(lockedSeqs, seq)
	}
	sort.Ints(lockedSeqs)

	for _, seq := range lockedSeqs {
		pw := priorBySeq[seq]
		ids := append([]string(nil), lockedBySeq[seq]...)
		sort.Strings(ids)
		waves = append(waves, PlannedWave{
			WaveID:           uuid.NewString(),
			Name:             pw.Name,
			Sequence:         len(waves) + 1,
			WindowStart:      pw.WindowStart,
			WindowEnd:        pw.WindowEnd,
			Concurrency:      concurrency,
			VMIDs:            ids,
			LockedVMIDs:      append([]string(nil), ids...),
			DependsOnWaveIDs: []string{},
		})
	}

	if len(movableIDs) > 0 {
		groups := buildGroups(movableIDs, req.Dependencies, req.Priority)
		extraWaves := assignGroupsToWaves(groups, req.MigrationWindows, req.MaxVMsPerWave, concurrency)
		for i := range extraWaves {
			extraWaves[i].Sequence = len(waves) + 1
			if extraWaves[i].Name == "" || len(lockedSeqs) > 0 && strings.HasPrefix(extraWaves[i].Name, "Wave ") {
				extraWaves[i].Name = fmt.Sprintf("Wave %d", extraWaves[i].Sequence)
			}
			waves = append(waves, extraWaves[i])
		}
	}

	// Wire sequential depends_on_wave_ids.
	for i := range waves {
		waves[i].Sequence = i + 1
		if i == 0 {
			waves[i].DependsOnWaveIDs = []string{}
		} else {
			waves[i].DependsOnWaveIDs = []string{waves[i-1].WaveID}
		}
	}

	return WavePlanDoc{
		SchemaVersion: SchemaVersion,
		PlanID:        uuid.NewString(),
		ProjectID:     req.ProjectID,
		PlanVersion:   version,
		MigrationPath: req.MigrationPath,
		Concurrency:   concurrency,
		Waves:         waves,
		BlockedVMs:    blocked,
	}, nil
}

func isInFlight(vm VMInput) bool {
	ls := strings.ToUpper(strings.TrimSpace(vm.LifecycleState))
	rs := strings.ToUpper(strings.TrimSpace(vm.RsyncStatus))
	return ls == "RUNNING" || ls == "MIGRATING" || rs == "RUNNING" || rs == "IN_PROGRESS"
}

func clampConcurrency(c int) int {
	if c < 1 {
		return 1
	}
	if c > 5 {
		return 5
	}
	return c
}

// buildGroups computes connected components over dependencies restricted to readyIDs,
// sorted deterministically by (lowest priority number, lexicographically smallest VM ID).
func buildGroups(readyIDs []string, deps []DependencyEdge, priority map[string]int) []vmGroup {
	if len(readyIDs) == 0 {
		return nil
	}
	parent := make(map[string]string, len(readyIDs))
	for _, id := range readyIDs {
		parent[id] = id
	}
	var find func(string) string
	find = func(x string) string {
		for parent[x] != x {
			parent[x] = parent[parent[x]]
			x = parent[x]
		}
		return x
	}
	union := func(a, b string) {
		ra, rb := find(a), find(b)
		if ra == rb {
			return
		}
		if ra < rb {
			parent[rb] = ra
		} else {
			parent[ra] = rb
		}
	}

	for _, e := range deps {
		if _, okA := parent[e.From]; !okA {
			continue
		}
		if _, okB := parent[e.To]; !okB {
			continue
		}
		union(e.From, e.To)
	}

	compMap := make(map[string][]string)
	for _, id := range readyIDs {
		root := find(id)
		compMap[root] = append(compMap[root], id)
	}

	groups := make([]vmGroup, 0, len(compMap))
	for _, members := range compMap {
		sort.Strings(members)
		bestPrio := 100
		for _, id := range members {
			if p, ok := priority[id]; ok && p < bestPrio {
				bestPrio = p
			}
		}
		groups = append(groups, vmGroup{vms: members, priority: bestPrio})
	}

	sort.Slice(groups, func(i, j int) bool {
		if groups[i].priority != groups[j].priority {
			return groups[i].priority < groups[j].priority
		}
		return groups[i].vms[0] < groups[j].vms[0]
	})
	return groups
}

func assignGroupsToWaves(groups []vmGroup, windows []MigrationWindow, maxPerWave int, concurrency int) []PlannedWave {
	if len(groups) == 0 {
		return []PlannedWave{}
	}

	var waves []PlannedWave

	if len(windows) > 0 {
		// Assign priority-ordered groups across configured migration windows.
		// If a window specifies MaxVMs, respect it (never splitting a single dependency group).
		// Otherwise distribute groups deterministically across windows in chunks.
		hasCaps := false
		for _, w := range windows {
			if w.MaxVMs > 0 {
				hasCaps = true
				break
			}
		}
		if hasCaps {
			winIdx := 0
			for _, g := range groups {
				for winIdx < len(windows)-1 {
					capLimit := windows[winIdx].MaxVMs
					if capLimit <= 0 {
						break
					}
					if winIdx < len(waves) && len(waves[winIdx].VMIDs) > 0 && len(waves[winIdx].VMIDs)+len(g.vms) > capLimit {
						winIdx++
						continue
					}
					break
				}
				for len(waves) <= winIdx {
					w := windows[len(waves)]
					name := strings.TrimSpace(w.Name)
					if name == "" {
						name = fmt.Sprintf("Wave %d", len(waves)+1)
					}
					waves = append(waves, PlannedWave{
						WaveID:           uuid.NewString(),
						Name:             name,
						Sequence:         len(waves) + 1,
						WindowStart:      w.Start,
						WindowEnd:        w.End,
						Concurrency:      concurrency,
						DependsOnWaveIDs: []string{},
					})
				}
				waves[winIdx].VMIDs = append(waves[winIdx].VMIDs, g.vms...)
			}
		} else {
			numWaves := len(windows)
			if len(groups) < numWaves {
				numWaves = len(groups)
			}
			perWave := (len(groups) + numWaves - 1) / numWaves
			for i := 0; i < numWaves; i++ {
				start := i * perWave
				if start >= len(groups) {
					break
				}
				end := start + perWave
				if end > len(groups) {
					end = len(groups)
				}
				w := windows[i]
				name := strings.TrimSpace(w.Name)
				if name == "" {
					name = fmt.Sprintf("Wave %d", i+1)
				}
				var vms []string
				for _, g := range groups[start:end] {
					vms = append(vms, g.vms...)
				}
				waves = append(waves, PlannedWave{
					WaveID:           uuid.NewString(),
					Name:             name,
					Sequence:         len(waves) + 1,
					WindowStart:      w.Start,
					WindowEnd:        w.End,
					Concurrency:      concurrency,
					VMIDs:            vms,
					DependsOnWaveIDs: []string{},
				})
			}
		}
	} else if maxPerWave > 0 {
		for _, g := range groups {
			if len(waves) == 0 || (len(waves[len(waves)-1].VMIDs) > 0 && len(waves[len(waves)-1].VMIDs)+len(g.vms) > maxPerWave) {
				waves = append(waves, PlannedWave{
					WaveID:           uuid.NewString(),
					Name:             fmt.Sprintf("Wave %d", len(waves)+1),
					Sequence:         len(waves) + 1,
					Concurrency:      concurrency,
					DependsOnWaveIDs: []string{},
				})
			}
			waves[len(waves)-1].VMIDs = append(waves[len(waves)-1].VMIDs, g.vms...)
		}
	} else {
		var all []string
		for _, g := range groups {
			all = append(all, g.vms...)
		}
		waves = append(waves, PlannedWave{
			WaveID:           uuid.NewString(),
			Name:             "Wave 1",
			Sequence:         1,
			Concurrency:      concurrency,
			VMIDs:            all,
			DependsOnWaveIDs: []string{},
		})
	}

	// Filter any empty waves and wire sequential depends_on_wave_ids.
	out := make([]PlannedWave, 0, len(waves))
	for _, w := range waves {
		if len(w.VMIDs) == 0 {
			continue
		}
		w.Sequence = len(out) + 1
		if len(out) == 0 {
			w.DependsOnWaveIDs = []string{}
		} else {
			w.DependsOnWaveIDs = []string{out[len(out)-1].WaveID}
		}
		out = append(out, w)
	}
	return out
}
