package constants

// Moderation report resolution actions.
const (
	ReportActionDismiss          = "DISMISS"
	ReportActionSuspendRecording = "SUSPEND_RECORDING"
	ReportActionBanUser          = "BAN_USER"
)

// Moderation report statuses.
const (
	ReportStatusPending   = "pending"
	ReportStatusResolved  = "resolved"
	ReportStatusDismissed = "dismissed"
)
