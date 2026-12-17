package api

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"recording-manager/internal/audio"
	"recording-manager/internal/models"
	"recording-manager/internal/store"
	"recording-manager/internal/studio"
)

// ---- Library ---------------------------------------------------------------------------------

const maxLibraryUpload = 600 << 20 // one bulk upload, all files together

func (a *API) listAssets(w http.ResponseWriter, r *http.Request) error {
	as, err := a.store.ListAssets(r.Context())
	if err != nil {
		return err
	}
	return writeJSON(w, as)
}

// uploadAssets keeps many audio files at once. Form fields (kind, tags,
// customer_id and the licence fields) apply to every file; kind "auto" or empty
// guesses from each file's length. Files that fail are listed, not fatal.
func (a *API) uploadAssets(w http.ResponseWriter, r *http.Request) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxLibraryUpload)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return fmt.Errorf("%w: upload at most %d MB at a time", store.ErrInvalid, maxLibraryUpload>>20)
		}
		return fmt.Errorf("%w: %v", store.ErrInvalid, err)
	}
	form := func(k string) *string {
		if _, ok := r.MultipartForm.Value[k]; !ok {
			return nil
		}
		v := r.FormValue(k)
		return &v
	}
	var tags *[]string
	if t := form("tags"); t != nil {
		list := strings.Split(*t, ",")
		tags = &list
	}
	kind := r.FormValue("kind")
	type failure struct {
		Name  string `json:"name"`
		Error string `json:"error"`
	}
	out := struct {
		Added  []models.LibraryAsset `json:"added"`
		Failed []failure             `json:"failed"`
	}{Added: []models.LibraryAsset{}, Failed: []failure{}}
	for _, hdr := range r.MultipartForm.File["file"] {
		err := func() error {
			if studio.Classify(hdr.Filename) != studio.KindAudio {
				return errors.New("not an audio file (mp3, wav, m4a, ogg, flac)")
			}
			f, err := hdr.Open()
			if err != nil {
				return err
			}
			defer f.Close()
			data, err := io.ReadAll(io.LimitReader(f, maxFile+1))
			if err != nil {
				return err
			}
			if len(data) > maxFile {
				return fmt.Errorf("larger than %d MB", maxFile>>20)
			}
			pcm, err := a.ffmpeg.Decode(r.Context(), data, 0)
			if err != nil {
				return errors.New("could not read that audio")
			}
			name, ext := store.AssetName(hdr.Filename)
			as := models.LibraryAsset{Ext: ext, Mime: studio.Mime(hdr.Filename), Data: data, DurationMs: audio.DurationMs(pcm), Kind: kind}
			if kind == "" || kind == "auto" {
				as.Kind = store.GuessKind(as.DurationMs)
			}
			in := store.AssetInput{Name: &name, Tags: tags, CustomerID: form("customer_id"), Source: form("source"),
				License: form("license"), Attribution: form("attribution"), LicenseURL: form("license_url"), SourceURL: form("source_url")}
			if err := a.store.AddAsset(r.Context(), &as, in, uid(r)); err != nil {
				return err
			}
			out.Added = append(out.Added, as)
			return nil
		}()
		if err != nil {
			msg := err.Error()
			for _, e := range []error{store.ErrInvalid, store.ErrConflict} {
				msg = strings.TrimPrefix(msg, e.Error()+": ")
			}
			out.Failed = append(out.Failed, failure{hdr.Filename, msg})
		}
	}
	if len(out.Added)+len(out.Failed) == 0 {
		return fmt.Errorf("%w: choose some audio files", store.ErrInvalid)
	}
	return writeJSON(w, out)
}

func (a *API) updateAsset(w http.ResponseWriter, r *http.Request) error {
	var in store.AssetInput
	if err := readJSON(r, &in); err != nil {
		return err
	}
	as, err := a.store.UpdateAsset(r.Context(), r.PathValue("id"), in)
	if err != nil {
		return err
	}
	return writeJSON(w, as)
}

func (a *API) deleteAsset(w http.ResponseWriter, r *http.Request) error {
	if err := a.store.DeleteAsset(r.Context(), r.PathValue("id")); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) assetAudio(w http.ResponseWriter, r *http.Request) error {
	as, err := a.store.GetAsset(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", as.Mime)
	w.Header().Set("Cache-Control", "private, max-age=3600")
	if r.URL.Query().Has("download") {
		w.Header().Set("Content-Disposition", `attachment; filename="`+filename(as.Name, strings.TrimPrefix(as.Ext, "."))+`"`)
	}
	serveBytes(w, r, as.Data)
	return nil
}

// useAsset copies library audio into a greeting as a kept file.
func (a *API) useAsset(w http.ResponseWriter, r *http.Request) error {
	f, err := a.store.UseAsset(r.Context(), r.PathValue("id"), r.PathValue("asset"), uid(r))
	if err != nil {
		return err
	}
	return writeJSON(w, f)
}

func (a *API) saveFileToLibrary(w http.ResponseWriter, r *http.Request) error {
	as, err := a.store.SaveFileToLibrary(r.Context(), r.PathValue("id"), uid(r))
	if err != nil {
		return err
	}
	return writeJSON(w, as)
}
