package repositories

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"gorm.io/gorm"

	"code-base-golang/internal/constants"
)

func TestCountWorkspaceDocuments(t *testing.T) {
	repo, mock := setupKeyframeRepoTest(t)
	wsID := uuid.New()

	mock.ExpectQuery(`SELECT count\(\*\) FROM "recordings" WHERE \(workspace_id = \$1 AND item_type = \$2\) AND "recordings"\."deleted_at" IS NULL`).
		WithArgs(wsID, constants.RecordingItemTypeDocument).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(7))

	count, err := repo.CountWorkspaceDocuments(context.Background(), wsID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if count != 7 {
		t.Fatalf("expected 7, got %d", count)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet expectations: %v", err)
	}
}

func TestRecordingAttachmentCRUD(t *testing.T) {
	t.Run("create attachment", func(t *testing.T) {
		repo, mock := setupKeyframeRepoTest(t)
		recID := uuid.New()
		docID := uuid.New()

		mock.ExpectBegin()
		mock.ExpectQuery(`INSERT INTO "recording_attachments" .* ON CONFLICT \("recording_id","document_id"\) DO NOTHING RETURNING "id"`).
			WithArgs(recID, docID, sqlmock.AnyArg(), sqlmock.AnyArg()).
			WillReturnRows(sqlmock.NewRows([]string{"id"}))
		mock.ExpectCommit()

		if err := repo.CreateRecordingAttachment(context.Background(), recID, docID); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatalf("unmet expectations: %v", err)
		}
	})

	t.Run("delete attachment success and not found", func(t *testing.T) {
		repo, mock := setupKeyframeRepoTest(t)
		recID := uuid.New()
		docID := uuid.New()

		mock.ExpectBegin()
		mock.ExpectExec(`DELETE FROM "recording_attachments" WHERE recording_id = \$1 AND document_id = \$2`).
			WithArgs(recID, docID).
			WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectCommit()

		if err := repo.DeleteRecordingAttachment(context.Background(), recID, docID); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		mock.ExpectBegin()
		mock.ExpectExec(`DELETE FROM "recording_attachments" WHERE recording_id = \$1 AND document_id = \$2`).
			WithArgs(recID, docID).
			WillReturnResult(sqlmock.NewResult(0, 0))
		mock.ExpectCommit()

		err := repo.DeleteRecordingAttachment(context.Background(), recID, docID)
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			t.Fatalf("expected ErrRecordNotFound, got %v", err)
		}
	})

	t.Run("count and list attachments", func(t *testing.T) {
		repo, mock := setupKeyframeRepoTest(t)
		recID := uuid.New()
		docID := uuid.New()
		attID := uuid.New()
		now := time.Now().UTC()

		mock.ExpectQuery(`SELECT count\(\*\) FROM "recording_attachments" JOIN recordings ON recordings\.id = recording_attachments\.document_id AND recordings\.deleted_at IS NULL WHERE recording_attachments\.recording_id = \$1`).
			WithArgs(recID).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))

		count, err := repo.CountRecordingAttachments(context.Background(), recID)
		if err != nil || count != 1 {
			t.Fatalf("expected count=1, err=nil; got %d, %v", count, err)
		}

		mock.ExpectQuery(`SELECT "recording_attachments"\."id","recording_attachments"\."recording_id","recording_attachments"\."document_id","recording_attachments"\."created_at" FROM "recording_attachments" JOIN recordings ON recordings\.id = recording_attachments\.document_id AND recordings\.deleted_at IS NULL WHERE recording_attachments\.recording_id = \$1 ORDER BY recording_attachments\.created_at ASC`).
			WithArgs(recID).
			WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "document_id", "created_at"}).
				AddRow(attID, recID, docID, now))
		mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE "recordings"\."id" = \$1 AND "recordings"\."deleted_at" IS NULL`).
			WithArgs(docID).
			WillReturnRows(sqlmock.NewRows([]string{"id", "title", "item_type"}).
				AddRow(docID, "Spec PDF", constants.RecordingItemTypeDocument))

		list, err := repo.ListRecordingAttachments(context.Background(), recID)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(list) != 1 || list[0].Document == nil || list[0].Document.Title != "Spec PDF" {
			t.Fatalf("unexpected attachment list: %+v", list)
		}
	})
}

func TestListRecordingsWithFilter_ItemType(t *testing.T) {
	repo, mock := setupKeyframeRepoTest(t)
	userID := uuid.New()
	docID := uuid.New()

	mock.ExpectQuery(`SELECT count\(\*\) FROM "recordings" WHERE user_id = \$1 AND item_type = \$2 AND "recordings"\."deleted_at" IS NULL`).
		WithArgs(userID, constants.RecordingItemTypeDocument).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE user_id = \$1 AND item_type = \$2 AND "recordings"\."deleted_at" IS NULL ORDER BY created_at DESC LIMIT \$3`).
		WithArgs(userID, constants.RecordingItemTypeDocument, 10).
		WillReturnRows(sqlmock.NewRows([]string{"id", "title", "item_type"}).
			AddRow(docID, "Contract.pdf", constants.RecordingItemTypeDocument))

	items, total, err := repo.ListRecordingsWithFilter(context.Background(), userID, RecordingFilter{
		ItemType: constants.RecordingItemTypeDocument,
		Limit:    10,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if total != 1 || len(items) != 1 || items[0].ItemType != constants.RecordingItemTypeDocument {
		t.Fatalf("unexpected items: total=%d, items=%+v", total, items)
	}
}

func TestClaimRecordingsByTokens_IncludesAttachedGuestDocuments(t *testing.T) {
	repo, mock := setupKeyframeRepoTest(t)
	userID := uuid.New()
	wsID := uuid.New()
	recID := uuid.New()
	docID := uuid.New()

	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE \(ownership_token IN \(\$1\) AND is_guest = TRUE\) AND "recordings"\."deleted_at" IS NULL`).
		WithArgs("guest-tok").
		WillReturnRows(sqlmock.NewRows([]string{"id", "ownership_token", "is_guest"}).
			AddRow(recID, "guest-tok", true))
	mock.ExpectQuery(`SELECT "document_id" FROM "recording_attachments" WHERE recording_id IN \(\$1\)`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"document_id"}).AddRow(docID))
	mock.ExpectQuery(`SELECT \* FROM "workspaces" WHERE \(owner_user_id = \$1 AND type = \$2\) AND "workspaces"\."deleted_at" IS NULL.*LIMIT \$3`).
		WithArgs(userID, constants.WorkspaceTypePersonal, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "owner_user_id", "type"}).
			AddRow(wsID, userID, constants.WorkspaceTypePersonal))
	mock.ExpectExec(`UPDATE "recordings" SET "expires_at"=\$1,"is_guest"=\$2,"user_id"=\$3,"workspace_id"=\$4,"updated_at"=\$5 WHERE \(id IN \(\$6,\$7\) AND is_guest = TRUE\) AND "recordings"\."deleted_at" IS NULL`).
		WithArgs(nil, false, userID, wsID, sqlmock.AnyArg(), recID, docID).
		WillReturnResult(sqlmock.NewResult(0, 2))
	mock.ExpectCommit()

	claimedIDs, err := repo.ClaimRecordingsByTokens(context.Background(), []string{"guest-tok"}, userID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(claimedIDs) != 2 {
		t.Fatalf("expected 2 claimed IDs (recording + attached doc), got %d", len(claimedIDs))
	}
}
