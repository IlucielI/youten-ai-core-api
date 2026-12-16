package dtos

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
)

func TestUserAIUsageFilter_SetDefaults(t *testing.T) {
	f := UserAIUsageFilter{}
	f.SetDefaults()
	assert.Equal(t, 1, f.Page)
	assert.Equal(t, 20, f.Limit)

	f2 := UserAIUsageFilter{Page: 2, Limit: 500}
	f2.SetDefaults()
	assert.Equal(t, 2, f2.Page)
	assert.Equal(t, 100, f2.Limit)
}

func TestUserAIUsageFilter_Validate(t *testing.T) {
	validWS := uuid.NewString()
	invalidWS := "not-a-uuid"

	tests := []struct {
		name    string
		filter  UserAIUsageFilter
		wantErr bool
	}{
		{
			name: "valid defaults",
			filter: UserAIUsageFilter{
				Page:  1,
				Limit: 20,
			},
			wantErr: false,
		},
		{
			name: "valid RFC3339 dates and workspace_id",
			filter: UserAIUsageFilter{
				StartDate:   "2026-12-01T00:00:00Z",
				EndDate:     "2026-12-16T23:59:59Z",
				WorkspaceID: &validWS,
				ServiceType: "llm_summary",
				Page:        1,
				Limit:       10,
			},
			wantErr: false,
		},
		{
			name: "valid YYYY-MM-DD dates",
			filter: UserAIUsageFilter{
				StartDate: "2026-12-01",
				EndDate:   "2026-12-16",
				Page:      1,
				Limit:     20,
			},
			wantErr: false,
		},
		{
			name: "invalid workspace_id",
			filter: UserAIUsageFilter{
				WorkspaceID: &invalidWS,
				Page:        1,
				Limit:       20,
			},
			wantErr: true,
		},
		{
			name: "invalid start_date",
			filter: UserAIUsageFilter{
				StartDate: "16-12-2026",
				Page:      1,
				Limit:     20,
			},
			wantErr: true,
		},
		{
			name: "invalid end_date",
			filter: UserAIUsageFilter{
				EndDate: "not-a-date",
				Page:    1,
				Limit:   20,
			},
			wantErr: true,
		},
		{
			name: "limit exceeds max",
			filter: UserAIUsageFilter{
				Page:  1,
				Limit: 101,
			},
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.filter.Validate()
			if tc.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}
