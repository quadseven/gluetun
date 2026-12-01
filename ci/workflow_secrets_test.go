package ci

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// verifyPrivateRunBlocks returns, per step of the verify-private job in the
// CI workflow, the script text of its run block (comment lines removed) and
// the number of the first line of that block.
func verifyPrivateRunBlocks(t *testing.T) (blocks []string, lineNumbers []int) {
	t.Helper()

	path := filepath.Join("..", ".github", "workflows", "ci.yml")
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading workflow: %s", err)
	}

	inJob := false
	inRun := false
	var current []string
	flush := func() {
		if inRun {
			blocks = append(blocks, strings.Join(current, "\n"))
		}
		inRun = false
		current = nil
	}

	const stepKeyIndent = 8
	for i, line := range strings.Split(string(content), "\n") {
		trimmed := strings.TrimSpace(line)
		indent := len(line) - len(strings.TrimLeft(line, " "))
		if indent == 2 && strings.HasSuffix(trimmed, ":") {
			flush()
			inJob = trimmed == "verify-private:"
			continue
		}
		if !inJob {
			continue
		}
		if trimmed == "" {
			continue
		}
		if inRun && indent > stepKeyIndent {
			if !strings.HasPrefix(trimmed, "#") {
				current = append(current, trimmed)
			}
			continue
		}
		flush()
		if indent == stepKeyIndent && strings.HasPrefix(trimmed, "run:") {
			inRun = true
			lineNumbers = append(lineNumbers, i+1)
			rest := strings.TrimSpace(strings.TrimPrefix(trimmed, "run:"))
			if rest != "" && rest != "|" && rest != ">" {
				current = append(current, rest)
			}
		}
	}
	flush()

	if len(blocks) == 0 {
		t.Fatal("no run block found in the verify-private job")
	}
	return blocks, lineNumbers
}

func Test_verifyPrivate_secretsNeverInScriptText(t *testing.T) {
	t.Parallel()

	secretExpression := regexp.MustCompile(`\$\{\{\s*secrets\.`)
	blocks, lineNumbers := verifyPrivateRunBlocks(t)
	for i, block := range blocks {
		if secretExpression.MatchString(block) {
			t.Errorf("run block at line %d interpolates a secret into the script text; "+
				"pass it with a step env variable instead", lineNumbers[i])
		}
	}
}

func Test_verifyPrivate_noEchoOrTracing(t *testing.T) {
	t.Parallel()

	banned := []*regexp.Regexp{
		regexp.MustCompile(`\becho\s+-e\b`),
		regexp.MustCompile(`\bset\s+-[a-zA-Z]*x`),
		regexp.MustCompile(`\bset\s+-o\s+xtrace\b`),
		regexp.MustCompile(`\bprintenv\b`),
		regexp.MustCompile(`(^|[;|&\s])env(\s*$|\s*[|;&])`),
		regexp.MustCompile(`\bcat\b.*\.(env|conf|json|ovpn)\b`),
	}
	blocks, lineNumbers := verifyPrivateRunBlocks(t)
	for i, block := range blocks {
		for _, expression := range banned {
			if expression.MatchString(block) {
				t.Errorf("run block at line %d matches %q", lineNumbers[i], expression)
			}
		}
	}
}

func Test_verifyPrivate_secretsReachRunnerWithPrintf(t *testing.T) {
	t.Parallel()

	blocks, lineNumbers := verifyPrivateRunBlocks(t)
	pipedToRunner := regexp.MustCompile(`^printf '[^']*' ("\$[A-Z0-9_]+"\s*)+\|\s*\./ci/runner\s+\S+$`)
	runnerSteps := 0
	for i, block := range blocks {
		if !strings.Contains(block, "./ci/runner") {
			continue
		}
		runnerSteps++
		oneLine := strings.Join(strings.Fields(block), " ")
		if !pipedToRunner.MatchString(oneLine) {
			t.Errorf("run block at line %d must be `printf <format> \"$VAR\"... | ./ci/runner <name>`, got %q",
				lineNumbers[i], oneLine)
		}
	}
	const expectedRunnerSteps = 7
	if runnerSteps != expectedRunnerSteps {
		t.Errorf("expected %d runner steps, found %d", expectedRunnerSteps, runnerSteps)
	}
}

func Test_verifyPrivate_masksDerivedLinesBeforeFirstUse(t *testing.T) {
	t.Parallel()

	blocks, lineNumbers := verifyPrivateRunBlocks(t)
	maskIndex := -1
	runnerIndex := -1
	for i, block := range blocks {
		if maskIndex == -1 && strings.Contains(block, "::add-mask::") {
			maskIndex = i
		}
		if runnerIndex == -1 && strings.Contains(block, "./ci/runner") {
			runnerIndex = i
		}
	}
	if maskIndex == -1 {
		t.Fatal("no step registers derived secret lines with ::add-mask::")
	}
	if runnerIndex != -1 && maskIndex > runnerIndex {
		t.Errorf("::add-mask:: (line %d) must come before the first runner step (line %d)",
			lineNumbers[maskIndex], lineNumbers[runnerIndex])
	}
}
