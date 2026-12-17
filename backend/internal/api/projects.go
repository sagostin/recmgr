package api

import (
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"

	"recording-manager/internal/audio"
	"recording-manager/internal/models"
	"recording-manager/internal/store"
	"recording-manager/internal/studio"
)

func (a *API) listProjects(w http.ResponseWriter, r *http.Request) error {
	ps, err := a.store.ListProjects(r.Context(), r.URL.Query().Get("customer_id"))
	if err != nil {
		return err
	}
	return writeJSON(w, ps)
}

func (a *API) getProject(w http.ResponseWriter, r *http.Request) error {
	p, err := a.store.GetProject(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	return writeJSON(w, p)
}

func (a *API) saveProject(w http.ResponseWriter, r *http.Request) error {
	var in store.ProjectInput
	if err := readJSON(r, &in); err != nil {
		return err
	}
	id, err := a.store.SaveProject(r.Context(), r.PathValue("id"), in, uid(r))
	if err != nil {
		return err
	}
	return a.getProjectByID(w, r, id)
}

func (a *API) getProjectByID(w http.ResponseWriter, r *http.Request, id string) error {
	p, err := a.store.GetProject(r.Context(), id)
	if err != nil {
		return err
	}
	return writeJSON(w, p)
}

func (a *API) deleteProject(w http.ResponseWriter, r *http.Request) error {
	if err := a.store.DeleteProject(r.Context(), r.PathValue("id"), r.URL.Query().Get("greetings") == "delete"); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) cloneProject(w http.ResponseWriter, r *http.Request) error {
	var in store.CloneInput
	if err := readJSON(r, &in); err != nil {
		return err
	}
	id, err := a.store.CloneProject(r.Context(), r.PathValue("id"), in, uid(r))
	if err != nil {
		return err
	}
	return a.getProjectByID(w, r, id)
}

func (a *API) copyGreetings(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		store.CopyOptions
		IDs []string `json:"ids"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	ids, err := a.store.CopyGreetings(r.Context(), in.IDs, in.CopyOptions, uid(r))
	if err != nil {
		return err
	}
	return writeJSON(w, map[string]any{"ids": ids})
}

// ---- Kept files -----------------------------------------------------------------------

func (a *API) listFiles(w http.ResponseWriter, r *http.Request) error {
	fs, err := a.store.ListFiles(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	return writeJSON(w, fs)
}

const maxFile = 80 << 20

func (a *API) uploadFile(w http.ResponseWriter, r *http.Request) error {
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		return fmt.Errorf("%w: %v", store.ErrInvalid, err)
	}
	f, hdr, err := r.FormFile("file")
	if err != nil {
		return fmt.Errorf("%w: missing file", store.ErrInvalid)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxFile))
	if err != nil {
		return err
	}
	if studio.Classify(hdr.Filename) != studio.KindAudio {
		return fmt.Errorf("%w: keep audio files here (mp3, wav, m4a, ogg, flac)", store.ErrInvalid)
	}
	file := models.File{GreetingID: r.PathValue("id"), Name: path.Base(hdr.Filename), Source: "upload", Mime: studio.Mime(hdr.Filename), Data: data}
	if pcm, err := a.ffmpeg.Decode(r.Context(), data, 0); err == nil {
		file.DurationMs = audio.DurationMs(pcm)
	} else {
		return fmt.Errorf("%w: could not read that audio file", store.ErrInvalid)
	}
	if err := a.store.AddFile(r.Context(), &file, uid(r)); err != nil {
		return err
	}
	return writeJSON(w, file)
}

func (a *API) fileAudio(w http.ResponseWriter, r *http.Request) error {
	f, err := a.store.GetFile(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", f.Mime)
	if r.URL.Query().Has("download") {
		ext := strings.TrimPrefix(path.Ext(f.Name), ".")
		w.Header().Set("Content-Disposition", `attachment; filename="`+filename(strings.TrimSuffix(f.Name, path.Ext(f.Name)), ext)+`"`)
	}
	serveBytes(w, r, f.Data)
	return nil
}

func (a *API) deleteFile(w http.ResponseWriter, r *http.Request) error {
	if err := a.store.DeleteFile(r.Context(), r.PathValue("id"), r.URL.Query().Has("force"), uid(r)); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
