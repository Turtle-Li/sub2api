package service

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDirectorScriptBreakdown(t *testing.T) {
	for _, mode := range []string{"script_breakdown", "breakdown", " DRAMA "} {
		normalized, ok := NormalizeCanvasDirectorMode(mode)
		require.True(t, ok)
		require.Equal(t, "script_breakdown", normalized)
		require.Equal(t, 7000, DirectorMaxOutputTokensForMode(mode))
	}
	for _, id := range []string{"comic_drama", "short_drama"} {
		require.Equal(t, id, FindDirectorPreset(id).ID)
		require.Equal(t, 6, FindDirectorPreset(id).DefaultShots)
	}
	input := CanvasDirectorRunInput{Mode: "breakdown", Prompt: strings.Repeat("雨", 11999) + "终"}
	sys, user, err := BuildDirectorPrompt(input, nil)
	require.NoError(t, err)
	require.Contains(t, user, input.Prompt)
	require.Contains(t, sys+user, "AI 漫剧")
	require.Contains(t, sys, "storyboard_brief")
	input.Prompt += "多"
	_, _, err = BuildDirectorPrompt(input, nil)
	require.ErrorIs(t, err, ErrDirectorInvalidInput)
	parsed, err := ParseDirectorScriptBreakdown("前言" + `{"title":"雨","characters":[{"name":"苏青","handle":" @ 苏 青 ","gender":"FEMALE","bound_voice_id":"forbidden","style_tags":["冷","冷"]},{"name":"甲","gender":"invalid"}],"scenes":[{"key":" old ","name":"巷","color":"green"}],"episodes":[{"summary":"遇袭","target_shots":20,"character_handles":["@苏青"],"scene_keys":["old"]},{"storyboard_brief":"入夜","target_shots":-1}],"complete":true}`)
	require.NoError(t, err)
	require.Equal(t, "9:16", parsed.AspectRatio)
	require.Equal(t, "苏青", parsed.Characters[0].Handle)
	require.Equal(t, "female", parsed.Characters[0].Gender)
	require.Empty(t, parsed.Characters[1].Gender)
	require.Equal(t, []string{"冷"}, parsed.Characters[0].StyleTags)
	require.Equal(t, "slate", parsed.Scenes[0].Color)
	require.Equal(t, 8, parsed.Episodes[0].TargetShots)
	require.Equal(t, 1, parsed.Episodes[1].TargetShots)
	require.Equal(t, []string{"苏青"}, parsed.Episodes[0].CharacterHandles)
	b, err := json.Marshal(parsed.Characters[0])
	require.NoError(t, err)
	require.NotContains(t, string(b), "forbidden")
	var card map[string]any
	require.NoError(t, json.Unmarshal(b, &card))
	delete(card, "name")
	_, err = NormalizeCharacterCardSpec("苏青", card)
	require.NoError(t, err)
	for _, bad := range []string{"no object", `{"episodes":[]}`, `{"episodes":[{}]}`, `{"episodes":[{"summary":"x"}],"complete":false}`} {
		_, err = ParseDirectorScriptBreakdown(bad)
		require.ErrorIs(t, err, ErrDirectorInvalidOutput)
	}
}

func TestDirectorBreakdownLimitsAndCapabilities(t *testing.T) {
	caps := (&CreativeCapabilityService{}).directorCapabilities(nil)
	require.Contains(t, caps["modes"], "script_breakdown")
	require.Contains(t, caps["operations"], "breakdown")
	require.Equal(t, "permanent_balance_only", caps["funding_source"])
	var input CanvasDirectorScriptBreakdownOutput
	input.Complete = true
	for i := 0; i < 13; i++ {
		input.Characters = append(input.Characters, DirectorScriptCharacter{Name: fmt.Sprintf("%d%s", i, strings.Repeat("青", 40)), AppearancePrompt: strings.Repeat("风", 1300)})
		input.Scenes = append(input.Scenes, DirectorScriptScene{Name: "巷"})
	}
	input.Episodes = []DirectorScriptEpisode{{Summary: "开场"}}
	raw, err := json.Marshal(input)
	require.NoError(t, err)
	parsed, err := ParseDirectorScriptBreakdown(string(raw))
	require.NoError(t, err)
	require.Len(t, parsed.Characters, 12)
	require.Len(t, parsed.Scenes, 12)
	require.Len(t, []rune(parsed.Characters[0].Handle), 32)
	require.Len(t, []rune(parsed.Characters[0].AppearancePrompt), 1200)
	require.Equal(t, 6, parsed.Episodes[0].TargetShots)
	input.Episodes = make([]DirectorScriptEpisode, 9)
	for i := range input.Episodes {
		input.Episodes[i].Summary = "场景"
	}
	raw, err = json.Marshal(input)
	require.NoError(t, err)
	_, err = ParseDirectorScriptBreakdown(string(raw))
	require.ErrorIs(t, err, ErrDirectorInvalidOutput)
}

func TestCanvasDramaShotValidation(t *testing.T) {
	for field, limit := range map[string]int{"shot_size": 32, "camera_move": 64, "keyframe_prompt": 4000, "speaker": 64} {
		for name, value := range map[string]string{"control": "雨\x00夜", "too_long": strings.Repeat("雨", limit+1), "at_limit": strings.Repeat("雨", limit)} {
			t.Run(field+"/"+name, func(t *testing.T) {
				raw, err := json.Marshal(map[string]string{field: value})
				require.NoError(t, err)
				var update CanvasDirectorNodeUpdate
				req := storyboardTestRequest()
				appendShot := CanvasDirectorAppendShot{Title: "雨", Prompt: "走"}
				require.NoError(t, json.Unmarshal(raw, &update))
				require.NoError(t, json.Unmarshal(raw, &req.Shots[0]))
				require.NoError(t, json.Unmarshal(raw, &appendShot))
				node := CanvasNode{Kind: "video-draft"}
				updateErr := update.apply(&node)
				validateErr := req.validate()
				patch := CanvasDirectorPatchRequest{Revision: 1, GraphVersion: CanvasExtensionVersion, AppendShots: []CanvasDirectorAppendShot{appendShot}}
				_, appendErr := patch.Compile(storyboardTestDocument())
				for _, err := range []error{updateErr, validateErr, appendErr} {
					if name == "at_limit" {
						require.NoError(t, err)
					} else {
						require.ErrorIs(t, err, ErrCanvasInvalid)
					}
				}
			})
		}
	}
}

func TestCanvasDramaShotWhitespace(t *testing.T) {
	req := storyboardTestRequest()
	shot := CanvasStoryboardShot{Title: "镜头", Prompt: "走", ShotSize: "　特写 ", CameraMove: "\t推\n", KeyframePrompt: " 静帧\n光影 ", Speaker: " @苏青 "}
	req.Shots = []CanvasStoryboardShot{shot}
	compiled, err := req.Compile(storyboardTestDocument())
	require.NoError(t, err)
	check := func(n CanvasNode) {
		t.Helper()
		require.Equal(t, "特写", n.ShotSize)
		require.Equal(t, "推", n.CameraMove)
		require.Equal(t, shot.KeyframePrompt, n.KeyframePrompt)
		require.Equal(t, "@苏青", n.Speaker)
	}
	check(compiled.Document.Nodes[2])
	patch := CanvasDirectorPatchRequest{Revision: 1, GraphVersion: CanvasExtensionVersion,
		Updates:     []CanvasDirectorNodeUpdate{{NodeID: compiled.Created.ShotNodeIDs[0], ShotSize: &shot.ShotSize, CameraMove: &shot.CameraMove, KeyframePrompt: &shot.KeyframePrompt, Speaker: &shot.Speaker}},
		AppendShots: []CanvasDirectorAppendShot{{Title: shot.Title, Prompt: shot.Prompt, ShotSize: shot.ShotSize, CameraMove: shot.CameraMove, KeyframePrompt: shot.KeyframePrompt, Speaker: shot.Speaker}}}
	updated, err := patch.Compile(compiled.Document)
	require.NoError(t, err)
	check(updated.Document.Nodes[2])
	check(updated.Document.Nodes[3])
	require.Equal(t, shot, req.Shots[0])
}

func TestCanvasDramaShotLifecycle(t *testing.T) {
	raw := `{"shots":[{"title":"雨","prompt":"走","shot_size":"特写","camera_move":"推","keyframe_prompt":"静帧","speaker":"@苏青"},{"title":"旧","prompt":"跑"}]}`
	parsed, err := ParseDirectorStoryboardBlueprint(raw, DirectorStoryboardParseOptions{Revision: 1})
	require.NoError(t, err)
	require.Empty(t, parsed.Blueprint.Shots[1].Speaker)
	compiled, err := parsed.StoryboardRequest.Compile(storyboardTestDocument())
	require.NoError(t, err)
	doc := compiled.Document
	check := func(n CanvasNode) {
		require.Equal(t, "特写", n.ShotSize)
		require.Equal(t, "推", n.CameraMove)
		require.Equal(t, "静帧", n.KeyframePrompt)
		require.Equal(t, "@苏青", n.Speaker)
	}
	check(doc.Nodes[1])
	check(doc.Duplicate().Nodes[1])
	n := doc.Nodes[1]
	patch := CanvasDirectorPatchRequest{Revision: 1, GraphVersion: CanvasExtensionVersion,
		Updates:     []CanvasDirectorNodeUpdate{{NodeID: doc.Nodes[2].ID, ShotSize: &n.ShotSize, CameraMove: &n.CameraMove, KeyframePrompt: &n.KeyframePrompt, Speaker: &n.Speaker}},
		AppendShots: []CanvasDirectorAppendShot{{Title: "新", Prompt: "跑", ShotSize: n.ShotSize, CameraMove: n.CameraMove, KeyframePrompt: n.KeyframePrompt, Speaker: n.Speaker}}}
	updated, err := patch.Compile(doc)
	require.NoError(t, err)
	check(updated.Document.Nodes[2])
	check(updated.Document.Nodes[3])
	require.Empty(t, doc.Nodes[2].Speaker)
	invalid := strings.Repeat("镜", 33)
	patch.Updates[0].ShotSize = &invalid
	_, err = patch.Compile(doc)
	require.ErrorIs(t, err, ErrCanvasInvalid)
	patch.Updates = nil
	patch.AppendShots[0].Speaker = "bad\x00"
	_, err = patch.Compile(doc)
	require.ErrorIs(t, err, ErrCanvasInvalid)
	require.Empty(t, doc.Nodes[2].ShotSize)
	for _, edit := range []func(*CanvasNode){
		func(n *CanvasNode) { n.ShotSize = strings.Repeat("近", 33) },
		func(n *CanvasNode) { n.CameraMove = strings.Repeat("推", 65) },
		func(n *CanvasNode) { n.KeyframePrompt = strings.Repeat("风", 4001) },
		func(n *CanvasNode) { n.Speaker = strings.Repeat("人", 65) },
		func(n *CanvasNode) { n.KeyframePrompt = "a\x00" },
		func(n *CanvasNode) { n.Kind = "note" },
	} {
		bad := doc.Duplicate()
		edit(&bad.Nodes[1])
		require.ErrorIs(t, bad.Validate(), ErrCanvasInvalid)
	}
}
