package ctrl

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"

	. "github.com/mickael-kerjean/filestash/server/common"
	"github.com/mickael-kerjean/filestash/server/model"

	"github.com/gorilla/mux"
)

//go:generate go run ../generator/emacs-el.go
var EmacsElConfig string = ""

// Org documents come from users, so their export must not run code or read
// server files. A LaTeX engine fed such a document can read any file the
// process can (kpathsea's openin_any=p is bypassed through variable expansion
// in file names), which is why PDF export is not offered and formula images
// are never rendered. This is evaluated after emacs.el so it also applies to
// emacs.el files written by older releases.
const emacsExportLockdown = `(progn
  (setq enable-local-variables nil
        enable-local-eval nil
        org-export-use-babel nil
        org-export-allow-bind-keywords nil)
  (defun filestash--drop-eval-macros (templates)
    (mapcar (lambda (m)
              (if (and (stringp (cdr m)) (string-prefix-p "(eval" (cdr m) t))
                  (cons (car m) "")
                m))
            templates))
  (advice-add 'org-macro--set-templates :filter-args
              (lambda (args) (cons (filestash--drop-eval-macros (car args)) (cdr args))))
  (advice-add 'org-macro-expand :filter-args
              (lambda (args) (list (car args) (filestash--drop-eval-macros (cadr args)))))
  (advice-add 'org-link-expand-abbrev :around
              (lambda (orig link)
                (let ((org-link-abbrev-alist-local
                       (seq-filter (lambda (a) (and (stringp (cdr a)) (not (string-match-p "%(" (cdr a)))))
                                   org-link-abbrev-alist-local)))
                  (funcall orig link))))
  (advice-add 'org-create-formula-image :override
              (lambda (&rest _) (error "LaTeX rendering is disabled"))))`

func emacsExport(emacsPath string, orgPath string, exportFn string, preload ...string) *exec.Cmd {
	args := []string{"--no-init-file", "--batch"}
	for _, expr := range preload {
		args = append(args, "--eval", expr)
	}
	args = append(
		args,
		"--load", GetAbsolutePath(CONFIG_PATH+"emacs.el"),
		"--eval", emacsExportLockdown,
		orgPath, "-f", exportFn,
	)
	return exec.Command(emacsPath, args...)
}

func FileExport(ctx *App, res http.ResponseWriter, req *http.Request) {
	http.SetCookie(res, &http.Cookie{
		Name:   "download",
		Value:  "",
		MaxAge: -1,
		Path:   "/",
	})
	header := res.Header()
	p := mux.Vars(req)
	mimeType := fmt.Sprintf("%s/%s", p["mtype0"], p["mtype1"])
	path, err := PathBuilder(ctx, strings.Replace(req.URL.Path, fmt.Sprintf("/api/export/%s/%s/%s", p["share"], p["mtype0"], p["mtype1"]), "", 1))
	if err != nil {
		SendErrorResult(res, err)
		return
	} else if model.CanRead(ctx) == false {
		SendErrorResult(res, ErrPermissionDenied)
		return
	}

	var tmpPath string = GetAbsolutePath(TMP_PATH, "/export_"+QuickString(10))
	var cmd *exec.Cmd
	var emacsPath string
	var outPath string
	reqMimeType := GetMimeType(path)
	if reqMimeType == "text/org" {
		if emacsPath, err = exec.LookPath("emacs"); err != nil {
			SendErrorResult(res, ErrMissingDependency)
			return
		}
		if runtime.GOOS == "darwin" {
			// on OSX, the default emacs isn't usable so we default to the one provided by `brew`
			if f, err := os.OpenFile("/usr/local/Cellar/emacs/", os.O_RDONLY, os.ModePerm); err == nil {
				if dirs, err := f.Readdirnames(0); err == nil {
					if len(dirs) > 0 {
						emacsPath = "/usr/local/Cellar/emacs/" + dirs[0] + "/bin/emacs"
					}
				}
			}
		}

		// initialise the default emacs.el
		if f, err := os.OpenFile(GetAbsolutePath(CONFIG_PATH+"emacs.el"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, os.ModePerm); err == nil {
			if _, err = f.Write([]byte(EmacsElConfig)); err != nil {
				SendErrorResult(res, ErrFilesystemError)
				return
			}
			if err = f.Close(); err != nil {
				SendErrorResult(res, ErrFilesystemError)
				return
			}
		}

		if mimeType == "text/html" {
			cmd = emacsExport(emacsPath, tmpPath+"/index.org", "org-html-export-to-html", "(setq org-html-extension \"org\")")
			outPath = "index.org.org"
		} else if mimeType == "text/calendar" {
			cmd = emacsExport(emacsPath, tmpPath+"/index.org", "org-icalendar-export-to-ics")
			outPath = "index.ics"
		} else if mimeType == "text/plain" {
			cmd = emacsExport(emacsPath, tmpPath+"/index.org", "org-ascii-export-to-ascii")
			outPath = "index.txt"
		} else if mimeType == "text/x-latex" {
			cmd = emacsExport(emacsPath, tmpPath+"/index.org", "org-latex-export-to-latex")
			outPath = "index.tex"
		} else if mimeType == "text/markdown" {
			cmd = emacsExport(emacsPath, tmpPath+"/index.org", "org-md-export-to-markdown")
			outPath = "index.md"
		} else if mimeType == "application/vnd.oasis.opendocument.text" {
			cmd = emacsExport(emacsPath, tmpPath+"/index.org", "org-odt-export-to-odt")
			outPath = "index.odt"
		} else if mimeType == "text/org" {
			outPath = "index.org"
		} else {
			SendErrorResult(res, ErrNotImplemented)
			return
		}

		os.MkdirAll(tmpPath, os.ModePerm)
		defer os.RemoveAll(tmpPath)
		f, err := os.OpenFile(tmpPath+"/index.org", os.O_WRONLY|os.O_CREATE, os.ModePerm)
		if err != nil {
			SendErrorResult(res, ErrFilesystemError)
			return
		}
		file, err := ctx.Backend.Cat(path)
		if err != nil {
			SendErrorResult(res, err)
			return
		}
		io.Copy(f, file)

		if cmd != nil {
			var stdout, stderr bytes.Buffer
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr
			if err = cmd.Run(); err != nil {
				Log.Error(fmt.Sprintf("stdout:%s | stderr:%s", string(stdout.Bytes()), string(stderr.Bytes())))
				SendErrorResult(res, NewError(fmt.Sprintf("emacs has quitted: '%s'", err.Error()), 400))
				return
			}
		}

		f, err = os.OpenFile(tmpPath+"/"+outPath, os.O_RDONLY, os.ModePerm)
		if err != nil {
			SendErrorResult(res, ErrFilesystemError)
			return
		}
		header.Set("Content-Type", mimeType)
		header.Set("X-XSS-Protection", "1; mode=block")
		header.Set("Content-Security-Policy", "script-src 'unsafe-inline' 'unsafe-eval' orgmode.org")
		io.Copy(res, f)
		return
	} else if strings.HasPrefix(reqMimeType, "image/") {
		file, err := ctx.Backend.Cat(path)
		if err != nil {
			SendErrorResult(res, err)
			return
		}
		header.Set("Content-Type", reqMimeType)
		header.Set("Content-Security-Policy", "script-src 'none'")
		io.Copy(res, file)
		return
	}

	SendErrorResult(res, ErrNotImplemented)
	return
}
