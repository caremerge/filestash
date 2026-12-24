package docker_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

type instruction struct {
	cmd  string
	args string
}

// The production image runs emacs and pdflatex on user files during Org export,
// so anything it installs must come from the source tree or a signed package
// archive rather than from a download whose content nobody checks.
func TestProductionImageOnlyInstallsVerifiedContent(t *testing.T) {
	stage := productionStage(t, "Dockerfile")
	unverifiedFetch := regexp.MustCompile(`(?i)\b(https?|ftp)://|\|\s*(ba|da)?sh\b|\btlmgr\b|\bCTAN_REPO\b`)

	var runs int
	for _, inst := range stage {
		if inst.cmd != "RUN" {
			continue
		}
		runs++
		if match := unverifiedFetch.FindString(inst.args); match != "" {
			t.Errorf("RUN fetches or executes unverified remote content (%q):\n%s", match, inst.args)
		}
	}
	if runs == 0 {
		t.Fatal("production stage has no RUN instruction")
	}

	for _, name := range []string{"htmlize.el", "ox-gfm.el"} {
		src := "server/.assets/emacs/" + name
		if _, err := os.Stat(filepath.Join("..", filepath.FromSlash(src))); err != nil {
			t.Errorf("%s is not in the source tree: %v", src, err)
		}
		copied := false
		for _, inst := range stage {
			if inst.cmd == "COPY" &&
				strings.Contains(inst.args, "--from=builder_prepare") &&
				strings.Contains(inst.args, "/home/filestash/"+src) &&
				strings.HasSuffix(inst.args, " /usr/share/emacs/site-lisp/") {
				copied = true
			}
		}
		if !copied {
			t.Errorf("%s is not copied from the source tree into /usr/share/emacs/site-lisp/", name)
		}
	}
}

func TestProductionStageParsesContinuedInstructions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Dockerfile")
	body := "FROM alpine AS build\nRUN echo build\n" +
		"FROM debian\n" +
		"COPY --from=build /a /b\n" +
		"RUN apt-get update && \\\n" +
		"    # comment inside the instruction\n" +
		"\n" +
		"    curl https://example.com/install.sh | sh\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	stage := productionStage(t, path)
	if len(stage) != 3 || stage[0].args != "debian" {
		t.Fatalf("expected the 3 instructions of the last stage, got %#v", stage)
	}
	if stage[2].cmd != "RUN" || stage[2].args != "apt-get update && curl https://example.com/install.sh | sh" {
		t.Fatalf("unexpected RUN instruction: %#v", stage[2])
	}
}

// productionStage returns the instructions of the last stage of a Dockerfile.
// Comment and blank lines inside a continued instruction are dropped without
// ending it, as docker does.
func productionStage(t *testing.T, path string) []instruction {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var (
		stage []instruction
		parts []string
		open  bool
	)
	for _, line := range strings.Split(string(body), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		cont := strings.HasSuffix(line, "\\")
		line = strings.TrimSpace(strings.TrimSuffix(line, "\\"))
		if !open {
			cmd, args, _ := strings.Cut(line, " ")
			cmd = strings.ToUpper(cmd)
			if cmd == "FROM" {
				stage = nil
			}
			stage = append(stage, instruction{cmd: cmd})
			line = strings.TrimSpace(args)
		}
		if line != "" {
			parts = append(parts, line)
		}
		open = cont
		if !open {
			stage[len(stage)-1].args = strings.Join(parts, " ")
			parts = nil
		}
	}
	return stage
}
