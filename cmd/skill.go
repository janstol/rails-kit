package cmd

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"
)

const (
	skillTargetClaude = "claude"
	skillTargetCodex  = "codex"
	skillTargetAll    = "all"
)

var skillCmd = &cobra.Command{
	Use:   "skill",
	Short: "Install or remove the rails-kit agent skill",
}

func init() {
	rootCmd.AddCommand(skillCmd)
}

func skillTargets(value string) ([]string, error) {
	switch value {
	case skillTargetClaude:
		return []string{skillTargetClaude}, nil
	case skillTargetCodex:
		return []string{skillTargetCodex}, nil
	case skillTargetAll:
		return []string{skillTargetClaude, skillTargetCodex}, nil
	default:
		return nil, fmt.Errorf("invalid skill target %q: expected claude, codex, or all", value)
	}
}

func validateSkillScope(local, global bool) error {
	if local && global {
		return fmt.Errorf("--local and --global are mutually exclusive")
	}
	return nil
}

func skillDir(target string, local, validateLocal bool) (string, error) {
	var root string
	if local {
		if validateLocal || rootFlag == "" {
			var err error
			root, err = resolveRailsRoot()
			if err != nil {
				return "", err
			}
		} else {
			root = rootFlag
		}
	} else {
		var err error
		root, err = os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("finding home directory: %w", err)
		}
	}

	dir, ok := skillDirectories[target]
	if !ok {
		return "", fmt.Errorf("invalid skill target %q", target)
	}
	return filepath.Join(root, dir), nil
}

var skillDirectories = map[string]string{
	skillTargetClaude: ".claude/skills/rails-kit",
	skillTargetCodex:  ".agents/skills/rails-kit",
}

func skillSpec(install bool) commandSpec {
	spec := commandSpec{
		project: "local_only", modes: []string{"text"},
		flags: map[string]flagRules{"target": {AcceptedValues: []string{skillTargetClaude, skillTargetCodex, skillTargetAll}}},
	}
	for _, local := range []bool{false, true} {
		base := "<home>"
		if local {
			base = "<root>"
		}
		for _, target := range []string{skillTargetClaude, skillTargetCodex} {
			dir := base + "/" + skillDirectories[target]
			effect := fileEffect{Operation: "remove_tree", Destination: dir, When: map[string]bool{"local": local}, Target: target}
			if install {
				effect.Operation = "write"
				effect.Destination += "/SKILL.md"
			}
			spec.effects = append(spec.effects, effect)
			if install && target == skillTargetCodex {
				effect.Destination = dir + "/agents/openai.yaml"
				spec.effects = append(spec.effects, effect)
			}
		}
	}
	return spec
}
