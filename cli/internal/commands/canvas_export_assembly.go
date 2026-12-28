package commands

import (
	"encoding/json"
	"errors"
	"sort"
	"time"
)

type canvasExportNode struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	VideoID   string `json:"video_id"`
	PinnedID  string `json:"pinned_id"`
	Voiceover string `json:"voiceover_audio_id"`
	Narration string `json:"narration"`
	X, Y      float64
}

type canvasExportSnapshot struct {
	ID       string `json:"id"`
	Revision int64  `json:"revision"`
	Document *struct {
		Assembly json.RawMessage                   `json:"assembly"`
		Nodes    []canvasExportNode                `json:"nodes"`
		Edges    []struct{ Source, Target string } `json:"edges"`
	} `json:"document"`
	Assets map[string]struct {
		Available bool       `json:"available"`
		Job       ttCutMedia `json:"job"`
	} `json:"assets"`
	Attempts []struct {
		NodeID      string     `json:"node_id"`
		Unavailable bool       `json:"unavailable"`
		CreatedAt   time.Time  `json:"created_at"`
		Job         ttCutMedia `json:"job"`
	} `json:"attempts"`
}

// canvasExportAssembly projects the board read API into an export request; it
// never saves to the board or calls the generation endpoints.
func canvasExportAssembly(raw json.RawMessage) (map[string]json.RawMessage, error) {
	var board canvasExportSnapshot
	if json.Unmarshal(raw, &board) != nil || board.Document == nil {
		return nil, errors.New("canvas returned no readable document")
	}
	return board.assembly(true)
}

// Only the cloud V1 renderer limits an inferred assembly to 16 shots.
func (board canvasExportSnapshot) assembly(cloud bool) (map[string]json.RawMessage, error) {
	assembly := map[string]json.RawMessage{}
	if raw := board.Document.Assembly; len(raw) != 0 && string(raw) != "null" {
		var err error
		assembly, err = jsonObject(raw)
		if err != nil {
			return nil, err
		}
		var saved []json.RawMessage
		if raw, ok := assembly["clips"]; ok && json.Unmarshal(raw, &saved) != nil {
			return nil, errors.New("invalid canvas assembly clips")
		}
		if len(saved) > 0 {
			// An authored edit list deliberately selects, orders and trims takes.
			return assembly, nil
		}
	}
	latest := make(map[string]int)
	pinned := make(map[string]string)
	for _, n := range board.Document.Nodes {
		if n.PinnedID != "" {
			pinned[n.ID] = n.PinnedID
		}
	}
	for i, a := range board.Attempts {
		if a.Unavailable || a.Job.Status != "completed" || a.Job.ID == "" {
			continue
		}
		prior, ok := latest[a.NodeID]
		pin := pinned[a.NodeID]
		if !ok || a.Job.ID == pin {
			latest[a.NodeID] = i
			continue
		}
		old := board.Attempts[prior]
		if old.Job.ID != pin && (a.CreatedAt.After(old.CreatedAt) || (a.CreatedAt.Equal(old.CreatedAt) && a.Job.ID > old.Job.ID)) {
			latest[a.NodeID] = i
		}
	}
	var nodes []canvasExportNode
	ids := make(map[string]string)
	for _, n := range board.Document.Nodes {
		switch n.Kind {
		case "video":
			a := board.Assets[n.ID]
			if a.Available && a.Job.Status == "completed" && n.VideoID != "" && a.Job.ID == n.VideoID {
				ids[n.ID] = n.VideoID
			}
		case "video-draft":
			if i, ok := latest[n.ID]; ok {
				ids[n.ID] = board.Attempts[i].Job.ID
			}
		}
		if ids[n.ID] != "" {
			nodes = append(nodes, n)
		}
	}
	if len(nodes) == 0 {
		return nil, errors.New("canvas has no completed video shots to export")
	}
	if cloud && len(nodes) > 16 {
		return nil, errors.New("canvas has more than 16 completed shots; choose clips in the canvas or pass --file")
	}
	sort.Slice(nodes, func(i, j int) bool {
		a, b := nodes[i], nodes[j]
		if a.X != b.X {
			return a.X < b.X
		}
		if a.Y != b.Y {
			return a.Y < b.Y
		}
		return a.ID < b.ID
	})
	indegree := make(map[string]int)
	next := make(map[string][]string)
	for _, e := range board.Document.Edges {
		if ids[e.Source] != "" && ids[e.Target] != "" && e.Source != e.Target {
			indegree[e.Target]++
			next[e.Source] = append(next[e.Source], e.Target)
		}
	}
	clips := make([]map[string]any, 0, len(nodes))
	for len(nodes) > 0 {
		index := 0 // If edges contain a cycle, break it in visual order.
		for i, n := range nodes {
			if indegree[n.ID] == 0 {
				index = i
				break
			}
		}
		n := nodes[index]
		nodes = append(nodes[:index], nodes[index+1:]...)
		clip := map[string]any{"node_id": n.ID, "video_id": ids[n.ID], "enabled": true, "video_volume": 1}
		if n.Voiceover != "" {
			clip["voiceover_audio_id"] = n.Voiceover
			clip["voiceover_volume"] = 1
		}
		clips = append(clips, clip)
		for _, target := range next[n.ID] {
			indegree[target]--
		}
	}
	setJSON(assembly, "clips", clips)
	return assembly, nil
}
