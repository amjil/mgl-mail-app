package imap

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type SyncState struct {
	ID            uuid.UUID  `json:"id"`
	AccountID     uuid.UUID  `json:"account_id"`
	FolderName    string     `json:"folder_name"`
	UIDValidity   uint32     `json:"uid_validity"`
	LastUID       uint32     `json:"last_uid"`
	HighestModSeq uint64     `json:"highest_modseq"`
	LastSyncedAt  *time.Time `json:"last_synced_at,omitempty"`
}

type SyncStore struct {
	pool *pgxpool.Pool
}

func NewSyncStore(pool *pgxpool.Pool) *SyncStore {
	return &SyncStore{pool: pool}
}

func (s *SyncStore) Get(ctx context.Context, accountID uuid.UUID, folderName string) (*SyncState, error) {
	const q = `
		SELECT id, account_id, folder_name,
		       COALESCE(uid_validity, 0),
		       COALESCE(last_uid, 0),
		       COALESCE(highest_modseq::text, '0'),
		       last_synced_at
		FROM mail_sync_states
		WHERE account_id = $1 AND folder_name = $2
	`
	var (
		st          SyncState
		uidValidity int64
		lastUID     int64
		modSeqText  string
	)
	err := s.pool.QueryRow(ctx, q, accountID, folderName).Scan(
		&st.ID, &st.AccountID, &st.FolderName,
		&uidValidity, &lastUID, &modSeqText, &st.LastSyncedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	st.UIDValidity = uint32(uidValidity)
	st.LastUID = uint32(lastUID)
	if ms, parseErr := strconv.ParseUint(modSeqText, 10, 64); parseErr == nil {
		st.HighestModSeq = ms
	}
	return &st, nil
}

func (s *SyncStore) ListByAccount(ctx context.Context, accountID uuid.UUID) ([]SyncState, error) {
	const q = `
		SELECT id, account_id, folder_name,
		       COALESCE(uid_validity, 0),
		       COALESCE(last_uid, 0),
		       COALESCE(highest_modseq::text, '0'),
		       last_synced_at
		FROM mail_sync_states
		WHERE account_id = $1
		ORDER BY folder_name ASC
	`
	rows, err := s.pool.Query(ctx, q, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]SyncState, 0)
	for rows.Next() {
		var (
			st          SyncState
			uidValidity int64
			lastUID     int64
			modSeqText  string
		)
		if err := rows.Scan(
			&st.ID, &st.AccountID, &st.FolderName,
			&uidValidity, &lastUID, &modSeqText, &st.LastSyncedAt,
		); err != nil {
			return nil, err
		}
		st.UIDValidity = uint32(uidValidity)
		st.LastUID = uint32(lastUID)
		if ms, parseErr := strconv.ParseUint(modSeqText, 10, 64); parseErr == nil {
			st.HighestModSeq = ms
		}
		out = append(out, st)
	}
	return out, rows.Err()
}

func (s *SyncStore) Upsert(ctx context.Context, accountID uuid.UUID, folderName string, uidValidity, lastUID uint32, highestModSeq uint64) error {
	const q = `
		INSERT INTO mail_sync_states (id, account_id, folder_name, uid_validity, last_uid, highest_modseq, last_synced_at)
		VALUES ($1, $2, $3, $4, $5, $6::numeric, NOW())
		ON CONFLICT (account_id, folder_name) DO UPDATE SET
			uid_validity   = EXCLUDED.uid_validity,
			last_uid       = EXCLUDED.last_uid,
			highest_modseq = EXCLUDED.highest_modseq,
			last_synced_at = NOW(),
			updated_at     = NOW()
	`
	_, err := s.pool.Exec(ctx, q,
		uuid.New(),
		accountID,
		folderName,
		int64(uidValidity),
		int64(lastUID),
		strconv.FormatUint(highestModSeq, 10),
	)
	return err
}
