package imap

import (
	"context"
	"fmt"
	"time"

	goimap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/google/uuid"

	"github.com/amjil/mgl-mail/backend/internal/account"
)

// AppendSent writes a complete MIME message into the account's \Sent folder and marks it \Seen.
func (s *Service) AppendSent(ctx context.Context, userID, accountID uuid.UUID, rawMIME []byte) (string, error) {
	if len(rawMIME) == 0 {
		return "", fmt.Errorf("%w: empty mime payload", ErrValidation)
	}
	var sentFolder string
	err := s.withAccountClient(ctx, userID, accountID, 45*time.Second, func(_ *account.Account, c *imapclient.Client) error {
		folder, err := findSentFolder(c)
		if err != nil {
			return err
		}
		sentFolder = folder

		appendCmd := c.Append(folder, int64(len(rawMIME)), &goimap.AppendOptions{
			Flags: []goimap.Flag{goimap.FlagSeen},
			Time:  time.Now(),
		})
		if _, err := appendCmd.Write(rawMIME); err != nil {
			_ = appendCmd.Close()
			return fmt.Errorf("imap append write: %w", err)
		}
		if err := appendCmd.Close(); err != nil {
			return fmt.Errorf("imap append close: %w", err)
		}
		if _, err := appendCmd.Wait(); err != nil {
			return fmt.Errorf("imap append wait: %w", err)
		}
		return nil
	})
	return sentFolder, err
}

func findSentFolder(c *imapclient.Client) (string, error) {
	items, err := c.List("", "*", nil).Collect()
	if err != nil {
		return "", fmt.Errorf("imap list for sent: %w", err)
	}
	for _, item := range items {
		if isSelectable(item.Attrs) && classifyFolderRole(item.Mailbox, item.Delim, item.Attrs) == "sent" {
			return item.Mailbox, nil
		}
	}
	return "", fmt.Errorf("%w: sent folder not found on mail provider", ErrValidation)
}
