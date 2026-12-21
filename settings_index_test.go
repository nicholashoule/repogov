package repogov

import (
	"fmt"
	"math/rand"
	"reflect"
	"strings"
	"testing"
)

// redundantRuleResultsReference is the original pairwise implementation,
// kept as the oracle for the indexed one.
func redundantRuleResultsReference(displayPath, label string, rules []string) []LayoutResult {
	var results []LayoutResult
	reported := make(map[string]bool)
	for _, broad := range rules {
		tool, inner := splitRule(broad)
		if !strings.HasSuffix(inner, ":*") {
			continue
		}
		prefix := strings.TrimSuffix(inner, ":*")
		for _, narrow := range rules {
			if narrow == broad || reported[narrow] {
				continue
			}
			nTool, nInner := splitRule(narrow)
			if nTool != tool {
				continue
			}
			if nInner == prefix || strings.HasPrefix(nInner, prefix+" ") || strings.HasPrefix(nInner, prefix+":") {
				reported[narrow] = true
				results = append(results, LayoutResult{
					Path:   displayPath,
					Status: Warn,
					Message: fmt.Sprintf("permissions.%s: rule %q appears redundant -- broader rule %q already covers it -- FIX: remove the narrower rule",
						label, narrow, broad),
				})
			}
		}
	}
	return results
}

// The indexed audit must report exactly what the pairwise one did: same
// rules, same broad rule named, same order (duplicates, overlapping
// prefixes, empty prefixes and bare tools included).
func TestRedundantRuleResults_MatchesPairwise(t *testing.T) {
	tools := []string{"Bash", "Read", "Edit"}
	words := []string{"", "go", "go test", "go test ./...", "gofmt", "git", "git log", "npm run", "x:y", " "}
	rng := rand.New(rand.NewSource(1))
	for iter := 0; iter < 3000; iter++ {
		n := rng.Intn(14)
		rules := make([]string, n)
		for i := range rules {
			tool, w := tools[rng.Intn(len(tools))], words[rng.Intn(len(words))]
			switch rng.Intn(4) {
			case 0:
				rules[i] = tool
			case 1:
				rules[i] = tool + "(" + w + ")"
			default:
				rules[i] = tool + "(" + w + ":*)"
			}
		}
		got := redundantRuleResults("p", "allow", rules)
		want := redundantRuleResultsReference("p", "allow", rules)
		if len(got) == 0 && len(want) == 0 {
			continue
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("rules %q:\n got %v\nwant %v", rules, got, want)
		}
	}
}

// Linear, not quadratic: 50k distinct prefix rules (which took minutes
// pairwise) finish quickly.
func TestRedundantRuleResults_LargeListIsFast(t *testing.T) {
	rules := make([]string, 50000)
	for i := range rules {
		rules[i] = fmt.Sprintf("Bash(c%d:*)", i)
	}
	if got := redundantRuleResults("p", "allow", rules); len(got) != 0 {
		t.Fatalf("distinct prefixes are not redundant, got %d results", len(got))
	}
}
