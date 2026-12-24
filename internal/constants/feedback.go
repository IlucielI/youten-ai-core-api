package constants

const (
	FeedbackCategoryBug         = "bug"
	FeedbackCategoryFeature     = "feature"
	FeedbackCategoryImprovement = "improvement"
	FeedbackCategoryPraise      = "praise"
	FeedbackCategoryGeneral     = "general"
)

const (
	FeedbackStatusNew = "new"
)

const (
	MaxFeedbackAttachmentSizeBytes = 10 * 1024 * 1024 // 10MB
	MaxFeedbackAttachmentsCount    = 5
)
