package broker

import "github.com/alpertarhan/agent-mesh/internal/codex"

var codexLoaded = codex.LoadedThreadIDs

type codexThreadSnapshot struct {
	known  bool
	loaded map[string]bool
}

func codexThreadSnapshotFunc() codexThreadSnapshot {
	ids, err := codexLoaded()
	if err != nil || ids == nil {
		return codexThreadSnapshot{}
	}
	loaded := make(map[string]bool, len(ids))
	for _, id := range ids {
		loaded[id] = true
	}
	return codexThreadSnapshot{known: true, loaded: loaded}
}
