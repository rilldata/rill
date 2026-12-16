package ai

// PreloadSkills exposes preloadSkills to the external test package.
var PreloadSkills = preloadSkills

// CheckSlackConfigured, ValidExplore and CheckNotificationTemplate expose the checks of the alert and report tools to the external test package.
var (
	CheckSlackConfigured      = checkSlackConfigured
	ValidExplore              = validExplore
	CheckNotificationTemplate = checkNotificationTemplate
)
