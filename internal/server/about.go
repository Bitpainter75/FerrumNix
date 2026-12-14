package server

import (
	"context"
	"net/http"
	"os/exec"
	"runtime"
	"runtime/debug"
	"sort"
	"sync"
	"time"
)

// SourceURL ist der Ort des Quelltexts. Die AGPL verlangt, dass jeder, der FerrumNix über das Netz
// benutzt, an den Quelltext der laufenden Fassung kommt; wer eine veränderte Fassung betreibt,
// trägt hier seinen eigenen Ort ein.
const SourceURL = "https://github.com/Bitpainter75/FerrumNix"

// License ist die Lizenz von FerrumNix selbst.
const License = "AGPL-3.0-or-later"

type aboutModule struct {
	Path    string `json:"path"`
	Version string `json:"version"`
}

type aboutTool struct {
	Name  string `json:"name"`
	Found bool   `json:"found"`
}

// Externe Programme, die FerrumNix aufruft, wenn sie installiert sind.
var aboutTools = []string{"pdftotext", "pdftoppm", "ocrmypdf", "apprise", "tesseract", "gs", "weasyprint", "borg", "ssh", "qpdf", "pikepdf", "ffmpeg", "ffprobe", "rclone", "jpegtran", "heif-thumbnailer"}

// Python-Bibliotheken unter den Programmen: vorhanden heißt, python3 kann sie laden. Einmal je
// Prozess geprüft, weil der Start von Python spürbar dauert.
var pythonLibs = map[string]bool{"pikepdf": true}

var (
	pythonLibOnce  sync.Once
	pythonLibFound = map[string]bool{}
)

func pythonLibAvailable(name string) bool {
	pythonLibOnce.Do(func() {
		python, err := exec.LookPath("python3")
		if err != nil {
			return
		}
		for lib := range pythonLibs {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			pythonLibFound[lib] = exec.CommandContext(ctx, python, "-I", "-c", "import "+lib).Run() == nil
			cancel()
		}
	})
	return pythonLibFound[name]
}

// handleAbout liefert die Angaben für die Seite "Über FerrumNix": Version, Lizenz, Ort des
// Quelltexts und die tatsächlich eingebauten Go-Module samt Version (aus dem Programm selbst
// gelesen, damit die Liste nie veraltet), dazu welche externen Programme vorhanden sind.
func (s *Server) handleAbout(w http.ResponseWriter, r *http.Request) {
	modules := []aboutModule{}
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, d := range info.Deps {
			m := d
			if d.Replace != nil {
				m = d.Replace
			}
			modules = append(modules, aboutModule{Path: m.Path, Version: m.Version})
		}
	}
	sort.Slice(modules, func(i, j int) bool { return modules[i].Path < modules[j].Path })
	tools := make([]aboutTool, 0, len(aboutTools))
	for _, name := range aboutTools {
		if pythonLibs[name] {
			tools = append(tools, aboutTool{Name: name, Found: pythonLibAvailable(name)})
			continue
		}
		_, err := exec.LookPath(name)
		tools = append(tools, aboutTool{Name: name, Found: err == nil})
	}
	version := s.o.Version
	if version == "" {
		version = "dev"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"version": version,
		"build":   s.o.Build,
		"license": License,
		"source":  SourceURL,
		"go":      runtime.Version(),
		"modules": modules,
		"tools":   tools,
	})
}
