// Package ttapiskill bundles the offline creative guide and its revision ledger.
package ttapiskill

import "embed"

//go:embed SKILL.md revisions.json topics/*.md
var TopicsFS embed.FS

var SkillMD, _ = TopicsFS.ReadFile("SKILL.md")
var RevisionsJSON, _ = TopicsFS.ReadFile("revisions.json")
