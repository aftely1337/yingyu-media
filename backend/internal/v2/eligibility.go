package v2

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

var restrictedFlags = map[string]struct{}{
	"restricted_pending_review":    {},
	"prior_hard_exclusion":         {},
	"contains_prior_hard_excluded": {},
}

// Eligibility holds the strict allowlist result. A resource is eligible only
// when it is explicitly normal + active and every resource it associates with
// (parent, children, relations, subject members, series members) is also
// eligible. The fixed-point pass removes any resource whose association points
// to restricted, pending, unknown or missing resources.
type Eligibility struct {
	Eligible        map[string]struct{}
	RawNormalActive map[string]struct{}
	Removed         map[string][]string
	RemovedByReason map[string]int
	SubjectID       map[string]string
	SeriesID        map[string]string
	Iterations      int
	RoundRemoved    []int
}

// ComputeEligibility computes the fixed-point compliant allowlist.
func ComputeEligibility(resources []Resource, subjects []Subject, series []Series) (*Eligibility, error) {
	byID := make(map[string]Resource, len(resources))
	for _, r := range resources {
		id := strings.TrimSpace(r.ResourceID)
		if id == "" {
			continue
		}
		if _, exists := byID[id]; exists {
			return nil, fmt.Errorf("duplicate resource_id %q in manifest", id)
		}
		byID[id] = r
	}

	subjectIDByResource := make(map[string]string)
	subjectMembersByResource := make(map[string][][]string)
	for _, s := range subjects {
		members := s.ResourceIDs
		if len(members) == 0 {
			members = s.Members
		}
		cleaned := make([]string, 0, len(members))
		seen := make(map[string]struct{}, len(members))
		for _, member := range members {
			member = strings.TrimSpace(member)
			if member == "" {
				continue
			}
			if _, ok := seen[member]; ok {
				continue
			}
			seen[member] = struct{}{}
			cleaned = append(cleaned, member)
		}
		for _, member := range cleaned {
			if _, ok := subjectIDByResource[member]; !ok {
				subjectIDByResource[member] = s.SubjectID
			}
			subjectMembersByResource[member] = append(subjectMembersByResource[member], cleaned)
		}
	}

	seriesIDByResource := make(map[string]string)
	seriesMembersByResource := make(map[string][][]string)
	seriesSubjectByResource := make(map[string]string)
	for _, s := range series {
		cleaned := make([]string, 0, len(s.Members))
		seen := make(map[string]struct{}, len(s.Members))
		for _, member := range s.Members {
			member = strings.TrimSpace(member)
			if member == "" {
				continue
			}
			if _, ok := seen[member]; ok {
				continue
			}
			seen[member] = struct{}{}
			cleaned = append(cleaned, member)
		}
		for _, member := range cleaned {
			if _, ok := seriesIDByResource[member]; !ok {
				seriesIDByResource[member] = s.SeriesID
			}
			if s.SubjectID != "" {
				seriesSubjectByResource[member] = s.SubjectID
			}
			seriesMembersByResource[member] = append(seriesMembersByResource[member], cleaned)
		}
	}

	raw := make(map[string]struct{})
	for id, r := range byID {
		if !resourceIDPattern.MatchString(id) {
			continue
		}
		if r.Sensitivity != "normal" || r.Status != "active" {
			continue
		}
		if hasRestrictedFlag(r.Flags) || resourceIsBT(r) {
			continue
		}
		raw[id] = struct{}{}
	}

	parent := make(map[string]string, len(raw))
	children := make(map[string][]string, len(raw))
	relationRefs := make(map[string][]string, len(raw))
	for id := range raw {
		r := byID[id]
		if p := strings.TrimSpace(r.ParentResourceID); p != "" {
			parent[id] = p
		}
		if len(r.ChildrenResourceIDs) > 0 {
			children[id] = append([]string(nil), r.ChildrenResourceIDs...)
		}
		refs := extractResourceIDs(r.Relations)
		for _, chain := range r.WrapperChain {
			chain = strings.TrimSpace(chain)
			if resourceIDPattern.MatchString(chain) {
				refs = append(refs, chain)
			}
		}
		if len(refs) > 0 {
			relationRefs[id] = uniqueStrings(refs)
		}
	}

	eligible := make(map[string]struct{}, len(raw))
	for id := range raw {
		eligible[id] = struct{}{}
	}

	result := &Eligibility{
		Eligible:        eligible,
		RawNormalActive: raw,
		Removed:         make(map[string][]string),
		RemovedByReason: make(map[string]int),
		SubjectID:       make(map[string]string, len(raw)),
		SeriesID:        make(map[string]string, len(raw)),
	}
	for {
		bad := make(map[string][]string)
		for id := range eligible {
			reasons := associationReasons(id, eligible, parent, children, relationRefs, subjectMembersByResource, seriesMembersByResource)
			if len(reasons) > 0 {
				bad[id] = reasons
			}
		}
		if len(bad) == 0 {
			break
		}
		result.Iterations++
		result.RoundRemoved = append(result.RoundRemoved, len(bad))
		for id := range bad {
			delete(eligible, id)
		}
	}
	// Explain each removed raw normal+active resource relative to the final
	// allowlist so every excluded file can be accounted for.
	for id := range raw {
		if _, ok := eligible[id]; ok {
			continue
		}
		reasons := associationReasons(id, eligible, parent, children, relationRefs, subjectMembersByResource, seriesMembersByResource)
		if len(reasons) == 0 {
			reasons = []string{"association"}
		}
		sort.Strings(reasons)
		result.Removed[id] = reasons
		result.RemovedByReason[strings.Join(reasons, "+")]++
	}
	for id := range eligible {
		if subject := subjectIDByResource[id]; subject != "" {
			result.SubjectID[id] = subject
		} else if subject := seriesSubjectByResource[id]; subject != "" {
			result.SubjectID[id] = subject
		}
		if series := seriesIDByResource[id]; series != "" {
			result.SeriesID[id] = series
		}
	}
	return result, nil
}

func associationReasons(
	id string,
	eligible map[string]struct{},
	parent map[string]string,
	children map[string][]string,
	relationRefs map[string][]string,
	subjectMembers map[string][][]string,
	seriesMembers map[string][][]string,
) []string {
	var reasons []string
	if p := parent[id]; p != "" {
		if _, ok := eligible[p]; !ok {
			reasons = append(reasons, "parent")
		}
	}
	for _, child := range children[id] {
		if _, ok := eligible[child]; !ok {
			reasons = append(reasons, "children")
			break
		}
	}
	for _, ref := range relationRefs[id] {
		if _, ok := eligible[ref]; !ok {
			reasons = append(reasons, "relations")
			break
		}
	}
	for _, members := range subjectMembers[id] {
		for _, member := range members {
			if _, ok := eligible[member]; !ok {
				reasons = append(reasons, "subject")
				break
			}
		}
		if containsString(reasons, "subject") {
			break
		}
	}
	for _, members := range seriesMembers[id] {
		for _, member := range members {
			if _, ok := eligible[member]; !ok {
				reasons = append(reasons, "series")
				break
			}
		}
		if containsString(reasons, "series") {
			break
		}
	}
	return uniqueStrings(reasons)
}

func hasRestrictedFlag(flags []string) bool {
	for _, flag := range flags {
		if _, ok := restrictedFlags[flag]; ok {
			return true
		}
	}
	return false
}

func resourceIsBT(r Resource) bool {
	if r.SourceRel != "" && IsBTRel(r.SourceRel) {
		return true
	}
	if r.TargetRel != "" && IsBTRel(r.TargetRel) {
		return true
	}
	if r.SourcePath == LegacySourceRoot+"/bt" || strings.HasPrefix(r.SourcePath, LegacySourceRoot+"/bt/") {
		return true
	}
	return false
}

func extractResourceIDs(raw json.RawMessage) []string {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil
	}
	var out []string
	var walk func(any)
	walk = func(v any) {
		switch typed := v.(type) {
		case string:
			s := strings.TrimSpace(typed)
			if resourceIDPattern.MatchString(s) {
				out = append(out, s)
			}
		case []any:
			for _, item := range typed {
				walk(item)
			}
		case map[string]any:
			for _, item := range typed {
				walk(item)
			}
		}
	}
	walk(value)
	return uniqueStrings(out)
}

func uniqueStrings(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	return out
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

// EligibleResourceIDs returns the sorted allowlist.
func (e *Eligibility) EligibleResourceIDs() []string {
	ids := make([]string, 0, len(e.Eligible))
	for id := range e.Eligible {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}
