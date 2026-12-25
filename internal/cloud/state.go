package cloud

import (
	"encoding/json"
	"fmt"
)

// The state of the last sync is kept in the folder of the MP3s itself and not in the database: if one of the two is
// put back from a backup or copied without the other, files that are only missing must not look like deleted ones.

// known is a file as both sides had it after the last sync.
type known struct {
	Version string `json:"version"` // in the app
	ETag    string `json:"etag"`    // version in the Nextcloud
	ID      string `json:"id"`      // ID in the Nextcloud, stays when the file is renamed
}

type state struct {
	Folder string           `json:"folder"` // in the Nextcloud
	Files  map[string]known `json:"files"`
}

// loadState returns the files of the last sync with folder, none if there was no such sync.
func (s *Sync) loadState(folder string) (map[string]known, error) {
	data, err := s.lib.SyncState()
	if err != nil {
		return nil, err
	}
	var st state
	if len(data) > 0 {
		if err := json.Unmarshal(data, &st); err != nil {
			return nil, fmt.Errorf("state of the last sync: %w", err)
		}
	}
	if st.Folder != folder || st.Files == nil {
		return map[string]known{}, nil
	}
	return st.Files, nil
}

func (s *Sync) saveState(folder string, files map[string]known) error {
	data, err := json.Marshal(state{folder, files})
	if err != nil {
		return err
	}
	return s.lib.SaveSyncState(data)
}
