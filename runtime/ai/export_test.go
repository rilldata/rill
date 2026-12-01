package ai

// PreloadSkills exposes preloadSkills to the external test package.
var PreloadSkills = preloadSkills

// CheckSlackConfigured and ValidExplore expose the checks of the alert and report tools to the external test package.
var (
	CheckSlackConfigured = checkSlackConfigured
	ValidExplore         = validExplore
)
