package server

import (
	"archive/zip"
	"errors"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"

	"github.com/SeeAge/setlist-manager/internal/msg"
)

const (
	maxAndroidApp  = 100 << 20 // bytes; the app has about 12 MB
	androidAppName = "setlist-manager.apk"
)

// AndroidApp describes the installation file that the server offers.
type AndroidApp struct {
	Size    int64 `json:"size"`    // bytes, 0 = there is none
	Changed int64 `json:"changed"` // Unix seconds
	// The installed app compares the code with its own and offers the update; 0 = not readable.
	VersionCode int64  `json:"versionCode"`
	Version     string `json:"version"`
}

// registerAndroidApp offers the Android app (docs/android.md) to all users. The server cannot build it, because the
// signing key is not in the repository: an administrator uploads the file, or puts it in the data folder.
func registerAndroidApp(mux *http.ServeMux, file string) {
	mux.HandleFunc("GET /api/android-app", signedIn(func(w http.ResponseWriter, r *http.Request) {
		var app AndroidApp
		info, err := os.Stat(file)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			httpError(w, http.StatusInternalServerError, err)
			return
		}
		if err == nil {
			app = AndroidApp{Size: info.Size(), Changed: info.ModTime().Unix()}
			if app.VersionCode, app.Version, err = apkVersion(file); err != nil {
				log.Printf("version of the Android app: %v", err) // the download works all the same
			}
		}
		writeJSON(w, http.StatusOK, app)
	}))

	mux.HandleFunc("GET /api/android-app/"+androidAppName, signedIn(func(w http.ResponseWriter, r *http.Request) {
		f, err := os.Open(file)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			httpError(w, http.StatusInternalServerError, err)
			return
		}
		w.Header().Set("Content-Type", "application/vnd.android.package-archive")
		w.Header().Set("Content-Disposition", `attachment; filename="`+androidAppName+`"`)
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeContent(w, r, androidAppName, info.ModTime(), f)
	}))

	mux.HandleFunc("PUT /api/android-app", signedIn(requireRole(RoleAdmin, func(w http.ResponseWriter, r *http.Request) {
		err := saveAndroidApp(file, http.MaxBytesReader(w, r.Body, maxAndroidApp))
		var tooLarge *http.MaxBytesError
		switch {
		case errors.As(err, &tooLarge):
			httpError(w, http.StatusRequestEntityTooLarge, msg.New("the file is too large (max. {max} MB)", "max", maxAndroidApp>>20))
		case errors.Is(err, errNoAndroidApp):
			httpError(w, http.StatusBadRequest, msg.New("this is not an Android app (APK)"))
		case err != nil:
			httpError(w, http.StatusInternalServerError, err)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	})))
}

var errNoAndroidApp = errors.New("not an APK")

// saveAndroidApp replaces the file only when the new one is complete and an APK.
func saveAndroidApp(file string, r io.Reader) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(file), ".upload-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // gone already if all went well
	_, err = io.Copy(tmp, r)
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	apk, err := zip.OpenReader(tmp.Name())
	if err != nil {
		return errNoAndroidApp
	}
	_, err = fs.Stat(apk, "AndroidManifest.xml")
	apk.Close()
	if err != nil {
		return errNoAndroidApp
	}
	return os.Rename(tmp.Name(), file)
}
