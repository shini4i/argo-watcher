package models

import (
	"fmt"
	"strings"
)

// GitopsRepo is where an application's image tags are written back.
type GitopsRepo struct {
	RepoUrl       string
	BranchName    string
	Path          string
	Filename      string
	RepoCachePath string
	// Inline is true when the tags are written into the marked fields of Filename
	// (normally the Application manifest) instead of an override file.
	Inline bool
}

// NewGitopsRepo resolves an application's write-back location from its write-back-mode
// annotation: "override" (the default) writes an override file beside spec.source,
// "inline" edits the file the four write-back-* annotations name. Any other mode, a
// missing required field, or HEAD in place of a branch name is an error.
func NewGitopsRepo(app *Application, repoCachePath string) (GitopsRepo, error) {
	var gitopsRepo GitopsRepo
	var err error

	switch mode := app.Metadata.Annotations[writeBackMode]; mode {
	case "", "override":
		gitopsRepo, err = extractGitOverrides(app.Metadata.Annotations, app, app.Spec.Sources == nil)
	case "inline":
		gitopsRepo, err = extractInlineTarget(app.Metadata.Annotations)
	default:
		return GitopsRepo{}, fmt.Errorf("unknown %s %q: use \"override\" or \"inline\"", writeBackMode, mode)
	}
	if err != nil {
		return gitopsRepo, err
	}

	if gitopsRepo.BranchName == "HEAD" {
		setting := managedGitBranch
		if !gitopsRepo.Inline && app.Spec.Sources == nil {
			setting = "spec.source.targetRevision"
		}
		return GitopsRepo{}, fmt.Errorf("cannot write back to HEAD: set %s to a branch name", setting)
	}

	gitopsRepo.RepoCachePath = repoCachePath
	return gitopsRepo, nil
}

// extractInlineTarget reads an inline write-back location. The Application manifest
// lives outside spec.source, so all four write-back-* annotations are required
// whether the app is single- or multi-source.
func extractInlineTarget(annotations map[string]string) (GitopsRepo, error) {
	gr := GitopsRepo{
		RepoUrl:    annotations[managedGitRepo],
		BranchName: annotations[managedGitBranch],
		Path:       annotations[managedGitPath],
		Filename:   annotations[managedGitFile],
		Inline:     true,
	}

	var missing []string
	for _, field := range []struct{ annotation, value string }{
		{managedGitRepo, gr.RepoUrl},
		{managedGitBranch, gr.BranchName},
		{managedGitPath, gr.Path},
		{managedGitFile, gr.Filename},
	} {
		if field.value == "" {
			missing = append(missing, field.annotation)
		}
	}
	if len(missing) > 0 {
		return gr, fmt.Errorf("inline write-back requires annotation(s): %s", strings.Join(missing, ", "))
	}

	return gr, nil
}

func extractGitOverrides(annotations map[string]string, app *Application, isSourceNil bool) (GitopsRepo, error) {
	gr := GitopsRepo{
		RepoUrl:    app.Spec.Source.RepoURL,
		BranchName: app.Spec.Source.TargetRevision,
		Path:       app.Spec.Source.Path,
	}

	fields := make(map[string]*string)

	if isSourceNil {
		fields[managedGitFile] = &gr.Filename
	} else {
		fields = map[string]*string{
			managedGitRepo:   &gr.RepoUrl,
			managedGitBranch: &gr.BranchName,
			managedGitPath:   &gr.Path,
			managedGitFile:   &gr.Filename,
		}
	}

	for key, value := range annotations {
		if field, ok := fields[key]; ok {
			*field = value
		}
	}

	// RepoUrl, BranchName and Path are mandatory: they come either from the
	// Application's source spec or the managed-git annotations, and a git
	// write-back cannot proceed without all three.
	var missing []string
	if gr.RepoUrl == "" {
		missing = append(missing, "RepoUrl")
	}
	if gr.BranchName == "" {
		missing = append(missing, "BranchName")
	}
	if gr.Path == "" {
		missing = append(missing, "Path")
	}
	if len(missing) > 0 {
		return gr, fmt.Errorf("invalid gitops repo: missing required field(s): %s", strings.Join(missing, ", "))
	}

	return gr, nil
}

// RepoCacheUsage describes the filesystem holding the repository cache on one replica
// and how many cached clones it holds. AvailableBytes excludes blocks reserved for root.
type RepoCacheUsage struct {
	TotalBytes     uint64 `json:"total_bytes"`
	UsedBytes      uint64 `json:"used_bytes"`
	AvailableBytes uint64 `json:"available_bytes"`
	Repos          int    `json:"repos"`
}
