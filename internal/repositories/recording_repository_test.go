package repositories

import (
	"context"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

func TestUpdateRecordingSourceMediaURL(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		repo, mock := setupKeyframeRepoTest(t)
		recID := uuid.New()
		sourceURL := "recordings/" + recID.String() + "/video.mp4"

		mock.ExpectBegin()
		mock.ExpectExec(`UPDATE "recordings" SET "source_media_url"=\$1,"updated_at"=\$2 WHERE id = \$3 AND "recordings"\."deleted_at" IS NULL`).
			WithArgs(sourceURL, sqlmock.AnyArg(), recID).
			WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectCommit()

		if err := repo.UpdateRecordingSourceMediaURL(context.Background(), recID, sourceURL); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatalf("unmet expectations: %v", err)
		}
	})

	t.Run("not found", func(t *testing.T) {
		repo, mock := setupKeyframeRepoTest(t)
		recID := uuid.New()
		sourceURL := "recordings/" + recID.String() + "/video.mp4"

		mock.ExpectBegin()
		mock.ExpectExec(`UPDATE "recordings" SET "source_media_url"=\$1,"updated_at"=\$2 WHERE id = \$3 AND "recordings"\."deleted_at" IS NULL`).
			WithArgs(sourceURL, sqlmock.AnyArg(), recID).
			WillReturnResult(sqlmock.NewResult(0, 0))
		mock.ExpectCommit()

		err := repo.UpdateRecordingSourceMediaURL(context.Background(), recID, sourceURL)
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			t.Fatalf("expected gorm.ErrRecordNotFound, got %v", err)
		}
	})

	t.Run("db error", func(t *testing.T) {
		repo, mock := setupKeyframeRepoTest(t)
		recID := uuid.New()
		sourceURL := "recordings/" + recID.String() + "/video.mp4"

		mock.ExpectBegin()
		mock.ExpectExec(`UPDATE "recordings" SET "source_media_url"=\$1,"updated_at"=\$2 WHERE id = \$3 AND "recordings"\."deleted_at" IS NULL`).
			WithArgs(sourceURL, sqlmock.AnyArg(), recID).
			WillReturnError(errors.New("db failure"))
		mock.ExpectRollback()

		if err := repo.UpdateRecordingSourceMediaURL(context.Background(), recID, sourceURL); err == nil {
			t.Fatal("expected error, got nil")
		}
	})
}
