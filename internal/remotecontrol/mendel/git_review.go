package mendel

// WithGitReview advertises the local Git Review UI independently of account cohorts.
// This presentation capability does not alter Git or filesystem authorization.
func WithGitReview(flags Flags) Flags {
	flags.ExperimentConfig.Experiments = mergeExperiments(flags.ExperimentConfig.Experiments, []Experiment{{
		KeyString: "enable-git-vcs-ui",
		Source:    experimentSourceLanguageServer,
	}})
	return flags
}
