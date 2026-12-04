package ai

import "github.com/purujawa06-bot/PURU-AI/internal/workspace"

// ActiveSkillsFor loads active skill names from the workspace-global
// <workspace>/skills/active-skills.txt indicator file.
func ActiveSkillsFor(a *Agent, _ *ProcessOptions) []string {
	if a == nil || a.Config == nil {
		return nil
	}
	names, err := workspace.ReadActiveSkillsFile(a.Config.Workspace)
	if err != nil {
		return nil
	}
	return names
}
