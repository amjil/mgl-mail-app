package imap

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	goimap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/google/uuid"

	"github.com/amjil/mgl-mail/backend/internal/account"
	"github.com/amjil/mgl-mail/backend/internal/mail"
	"github.com/amjil/mgl-mail/backend/internal/ws"
)

const (
	DefaultSyncLimit        = 100
	MaxSyncLimit            = 250
	DefaultFlagWindowSize   = 200
	DefaultListPageSize     = 50
	MaxListPageSize         = 100
	SearchFallbackScanLimit = 300
	AttachmentStreamTimeout = 120 * time.Second
)

var (
	ErrValidation         = errors.New("validation error")
	ErrUIDValidityChanged = errors.New("uid_validity changed; folder resync required")
	ErrMessageNotFound    = errors.New("message not found")
	ErrPartNotFound       = errors.New("attachment part not found")
	ErrAttachmentTooLarge = errors.New("attachment exceeds maximum download size")
)

type AddressInfo struct {
	Name    string `json:"name,omitempty"`
	Address string `json:"address"`
}

type MessageHeader struct {
	UID            uint32        `json:"uid"`
	UIDValidity    uint32        `json:"uid_validity"`
	FolderName     string        `json:"folder_name"`
	MessageID      string        `json:"message_id,omitempty"`
	Subject        string        `json:"subject"`
	From           []AddressInfo `json:"from"`
	To             []AddressInfo `json:"to"`
	CC             []AddressInfo `json:"cc,omitempty"`
	Date           int64         `json:"date"` // Unix milliseconds
	Size           int64         `json:"size"`
	Flags          []string      `json:"flags"`
	HasAttachments bool          `json:"has_attachments"`
}

type FlagUpdate struct {
	UID   uint32   `json:"uid"`
	Flags []string `json:"flags"`
}

type SyncResult struct {
	FolderName         string          `json:"folder_name"`
	UIDValidity        uint32          `json:"uid_validity"`
	UIDValidityChanged bool            `json:"uid_validity_changed"`
	LastUID            uint32          `json:"last_uid"`
	HighestModSeq      uint64          `json:"highest_modseq"`
	TotalMessages      uint32          `json:"total_messages"`
	Reconciled         bool            `json:"reconciled"`
	ReconcileFromUID   uint32          `json:"reconcile_from_uid,omitempty"`
	ExistingUIDs       []uint32        `json:"existing_uids"`
	NewMessages        []MessageHeader `json:"new_messages"`
	FlagUpdates        []FlagUpdate    `json:"flag_updates"`
}

type SearchMessagesResult struct {
	FolderName   string          `json:"folder_name"`
	UIDValidity  uint32          `json:"uid_validity"`
	Query        string          `json:"query"`
	TotalMatched int             `json:"total_matched"`
	Fallback     bool            `json:"fallback,omitempty"`
	Messages     []MessageHeader `json:"messages"`
}

type ListMessagesResult struct {
	FolderName         string          `json:"folder_name"`
	UIDValidity        uint32          `json:"uid_validity"`
	UIDValidityChanged bool            `json:"uid_validity_changed"`
	TotalMessages      uint32          `json:"total_messages"`
	HasMore            bool            `json:"has_more"`
	NextBeforeUID      uint32          `json:"next_before_uid,omitempty"`
	Messages           []MessageHeader `json:"messages"`
}

type MessageBodyResult struct {
	UID               uint32                `json:"uid"`
	UIDValidity       uint32                `json:"uid_validity"`
	FolderName        string                `json:"folder_name"`
	MessageID         string                `json:"message_id,omitempty"`
	InReplyTo         []string              `json:"in_reply_to,omitempty"`
	Subject           string                `json:"subject"`
	From              []AddressInfo         `json:"from"`
	To                []AddressInfo         `json:"to"`
	CC                []AddressInfo         `json:"cc,omitempty"`
	ReplyTo           []AddressInfo         `json:"reply_to,omitempty"`
	Date              int64                 `json:"date"`
	Flags             []string              `json:"flags"`
	TextBody          string                `json:"text_body,omitempty"`
	HTMLBody          string                `json:"html_body,omitempty"`
	Snippet           string                `json:"snippet,omitempty"`
	InlineAttachments []mail.AttachmentMeta `json:"inline_attachments"`
	Attachments       []mail.AttachmentMeta `json:"attachments"`
}

type BatchActionInput struct {
	Folder       string   `json:"folder"`
	UIDValidity  uint32   `json:"uid_validity"`
	UIDs         []uint32 `json:"uids"`
	Action       string   `json:"action"` // read | unread | star | unstar | move | trash | expunge
	TargetFolder string   `json:"target_folder,omitempty"`
}

type Service struct {
	accounts  *account.Service
	pool      *Pool
	syncStore *SyncStore
	emitter   ws.EventEmitter
}

func NewService(accounts *account.Service, pool *Pool, syncStore *SyncStore, emitter ws.EventEmitter) *Service {
	if emitter == nil {
		emitter = ws.NoopEmitter{}
	}
	return &Service{
		accounts:  accounts,
		pool:      pool,
		syncStore: syncStore,
		emitter:   emitter,
	}
}

func (s *Service) withAccountClient(
	ctx context.Context,
	userID, accountID uuid.UUID,
	timeout time.Duration,
	fn func(acc *account.Account, c *imapclient.Client) error,
) error {
	acc, err := s.accounts.Get(ctx, userID, accountID)
	if err != nil {
		return err
	}
	creds, err := s.accounts.ResolveFreshCredentials(ctx, acc)
	if err != nil {
		return err
	}
	err = s.pool.WithClient(ctx, acc, creds, timeout, func(c *imapclient.Client) error {
		return fn(acc, c)
	})
	var authErr *AuthError
	if errors.As(err, &authErr) {
		s.emitter.Emit(userID, accountID, ws.EventConnectionChanged, map[string]any{
			"status": "auth_error",
			"error":  authErr.Error(),
		})
	}
	return err
}

func (s *Service) ListFolders(ctx context.Context, userID, accountID uuid.UUID) ([]FolderInfo, error) {
	var folders []FolderInfo
	err := s.withAccountClient(ctx, userID, accountID, DefaultReadTimeout, func(_ *account.Account, c *imapclient.Client) error {
		var listOpts *goimap.ListOptions
		hasListStatus := c.Caps().Has(goimap.CapListStatus)
		if hasListStatus {
			listOpts = &goimap.ListOptions{
				ReturnStatus: &goimap.StatusOptions{
					NumMessages: true,
					NumUnseen:   true,
					UIDValidity: true,
				},
			}
		}

		items, err := c.List("", "*", listOpts).Collect()
		if err != nil {
			// Some providers advertise LIST-STATUS but fail it; fall back to a plain LIST.
			if hasListStatus {
				items, err = c.List("", "*", nil).Collect()
			}
			if err != nil {
				return fmt.Errorf("imap list folders: %w", err)
			}
		}

		folders = make([]FolderInfo, 0, len(items))
		for _, item := range items {
			selectable := isSelectable(item.Attrs)
			role := classifyFolderRole(item.Mailbox, item.Delim, item.Attrs)
			fi := FolderInfo{
				RawName:     item.Mailbox,
				DisplayName: leafFolderName(item.Mailbox, item.Delim),
				Role:        role,
				Selectable:  selectable,
			}
			if item.Delim != 0 {
				fi.Delimiter = string(item.Delim)
			}
			if item.Status != nil {
				if item.Status.NumMessages != nil {
					fi.Total = *item.Status.NumMessages
				}
				if item.Status.NumUnseen != nil {
					fi.Unread = *item.Status.NumUnseen
				}
				fi.UIDValidity = item.Status.UIDValidity
			} else if selectable && (role == "inbox" || role == "drafts" || role == "spam") {
				// Without LIST-STATUS, only fetch unread counts for core folders to limit round trips.
				st, stErr := c.Status(item.Mailbox, &goimap.StatusOptions{
					NumMessages: true,
					NumUnseen:   true,
					UIDValidity: true,
				}).Wait()
				if stErr == nil && st != nil {
					if st.NumMessages != nil {
						fi.Total = *st.NumMessages
					}
					if st.NumUnseen != nil {
						fi.Unread = *st.NumUnseen
					}
					fi.UIDValidity = st.UIDValidity
				}
			}
			folders = append(folders, fi)
		}
		sortFolders(folders)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return folders, nil
}

func (s *Service) GetSyncStatus(ctx context.Context, userID, accountID uuid.UUID) ([]SyncState, error) {
	if _, err := s.accounts.Get(ctx, userID, accountID); err != nil {
		return nil, err
	}
	return s.syncStore.ListByAccount(ctx, accountID)
}

func (s *Service) SyncFolder(
	ctx context.Context,
	userID, accountID uuid.UUID,
	folder string,
	limit int,
	minCachedUID uint32,
	forceInitial bool,
) (*SyncResult, error) {
	folder = strings.TrimSpace(folder)
	if folder == "" {
		folder = "INBOX"
	}
	if limit <= 0 {
		limit = DefaultSyncLimit
	}
	if limit > MaxSyncLimit {
		limit = MaxSyncLimit
	}

	prevState, err := s.syncStore.Get(ctx, accountID, folder)
	if err != nil {
		return nil, err
	}

	s.emitter.Emit(userID, accountID, ws.EventSyncStarted, map[string]any{
		"folder": folder,
	})

	var result *SyncResult
	err = s.withAccountClient(ctx, userID, accountID, DefaultReadTimeout, func(_ *account.Account, c *imapclient.Client) error {
		hasCondStore := c.Caps().Has(goimap.CapCondStore)
		sel, err := c.Select(folder, &goimap.SelectOptions{
			ReadOnly:  true,
			CondStore: hasCondStore,
		}).Wait()
		if err != nil {
			return fmt.Errorf("imap select %q: %w", folder, err)
		}

		uidValidityChanged := prevState != nil && prevState.UIDValidity != 0 && prevState.UIDValidity != sel.UIDValidity
		isInitial := prevState == nil || prevState.LastUID == 0 || uidValidityChanged || forceInitial

		res := &SyncResult{
			FolderName:         folder,
			UIDValidity:        sel.UIDValidity,
			UIDValidityChanged: uidValidityChanged,
			HighestModSeq:      sel.HighestModSeq,
			TotalMessages:      sel.NumMessages,
			ExistingUIDs:       make([]uint32, 0),
			NewMessages:        make([]MessageHeader, 0),
			FlagUpdates:        make([]FlagUpdate, 0),
		}

		if sel.NumMessages == 0 {
			res.LastUID = 0
			res.Reconciled = true
			res.ReconcileFromUID = 1
			result = res
			return nil
		}

		headerOpts := &goimap.FetchOptions{
			UID:           true,
			Flags:         true,
			Envelope:      true,
			RFC822Size:    true,
			InternalDate:  true,
			BodyStructure: &goimap.FetchItemBodyStructure{Extended: true},
		}

		if isInitial {
			startSeq, endSeq := seqTailWindow(sel.NumMessages, uint32(limit))
			var seqSet goimap.SeqSet
			seqSet.AddRange(startSeq, endSeq)
			msgs, err := c.Fetch(seqSet, headerOpts).Collect()
			if err != nil {
				return fmt.Errorf("imap initial fetch: %w", err)
			}
			var maxUID uint32
			for _, m := range msgs {
				hdr := bufferToHeader(m, folder, sel.UIDValidity)
				if hdr.UID > maxUID {
					maxUID = hdr.UID
				}
				res.NewMessages = append(res.NewMessages, hdr)
			}
			sortHeadersDesc(res.NewMessages)
			if prevState != nil && !uidValidityChanged && prevState.LastUID > maxUID {
				maxUID = prevState.LastUID
			}
			res.LastUID = maxUID
			result = res
			return nil
		}

		// Incrementally fetch new headers (UID > prevState.LastUID).
		maxUID := prevState.LastUID
		needFetchNew := sel.UIDNext == 0 || uint32(sel.UIDNext) > prevState.LastUID+1
		if needFetchNew {
			var newSet goimap.UIDSet
			newSet.AddRange(goimap.UID(prevState.LastUID+1), 0)
			msgs, err := c.Fetch(newSet, headerOpts).Collect()
			if err != nil {
				return fmt.Errorf("imap incremental fetch: %w", err)
			}
			for _, m := range msgs {
				if uint32(m.UID) <= prevState.LastUID {
					continue
				}
				hdr := bufferToHeader(m, folder, sel.UIDValidity)
				if hdr.UID > maxUID {
					maxUID = hdr.UID
				}
				res.NewMessages = append(res.NewMessages, hdr)
			}
			sortHeadersDesc(res.NewMessages)
		}
		res.LastUID = maxUID

		// Align remote deletions: query surviving UIDs only in the client cache window [minCachedUID, *].
		if minCachedUID > 0 {
			var recRange goimap.UIDSet
			recRange.AddRange(goimap.UID(minCachedUID), 0)
			if existingUIDs, rErr := listRangeUIDs(c, recRange, minCachedUID); rErr == nil {
				res.Reconciled = true
				res.ReconcileFromUID = minCachedUID
				res.ExistingUIDs = existingUIDs
			}
		}

		// Sync flags.
		if hasCondStore && prevState.HighestModSeq > 0 && sel.HighestModSeq > prevState.HighestModSeq {
			var rangeSet goimap.UIDSet
			rangeSet.AddRange(1, goimap.UID(prevState.LastUID))
			flagMsgs, fErr := c.Fetch(rangeSet, &goimap.FetchOptions{
				UID:          true,
				Flags:        true,
				ChangedSince: prevState.HighestModSeq,
			}).Collect()
			if fErr == nil {
				for _, m := range flagMsgs {
					res.FlagUpdates = append(res.FlagUpdates, FlagUpdate{
						UID:   uint32(m.UID),
						Flags: flagsToStrings(m.Flags),
					})
				}
			}
		} else {
			startSeq, endSeq := seqTailWindow(sel.NumMessages, DefaultFlagWindowSize)
			var seqSet goimap.SeqSet
			seqSet.AddRange(startSeq, endSeq)
			flagMsgs, fErr := c.Fetch(seqSet, &goimap.FetchOptions{
				UID:   true,
				Flags: true,
			}).Collect()
			if fErr == nil {
				for _, m := range flagMsgs {
					if uint32(m.UID) <= prevState.LastUID {
						res.FlagUpdates = append(res.FlagUpdates, FlagUpdate{
							UID:   uint32(m.UID),
							Flags: flagsToStrings(m.Flags),
						})
					}
				}
			}
		}

		result = res
		return nil
	})
	if err != nil {
		s.emitter.Emit(userID, accountID, ws.EventSyncFailed, map[string]any{
			"folder": folder,
			"error":  err.Error(),
		})
		return nil, err
	}

	if err := s.syncStore.Upsert(ctx, accountID, folder, result.UIDValidity, result.LastUID, result.HighestModSeq); err != nil {
		return nil, err
	}
	if len(result.NewMessages) > 0 && !result.UIDValidityChanged && !forceInitial && prevState != nil && prevState.LastUID > 0 {
		s.emitter.Emit(userID, accountID, ws.EventMessageNew, map[string]any{
			"folder":       folder,
			"uid_validity": result.UIDValidity,
			"count":        len(result.NewMessages),
			"latest_uid":   result.LastUID,
		})
	}
	if len(result.FlagUpdates) > 0 {
		s.emitter.Emit(userID, accountID, ws.EventMessageUpdated, map[string]any{
			"folder":       folder,
			"uid_validity": result.UIDValidity,
			"count":        len(result.FlagUpdates),
		})
	}
	s.emitter.Emit(userID, accountID, ws.EventSyncCompleted, map[string]any{
		"folder":               folder,
		"uid_validity":         result.UIDValidity,
		"uid_validity_changed": result.UIDValidityChanged,
		"last_uid":             result.LastUID,
		"new_count":            len(result.NewMessages),
	})
	return result, nil
}

func (s *Service) ListMessages(ctx context.Context, userID, accountID uuid.UUID, folder string, expectedUIDValidity, beforeUID uint32, limit int) (*ListMessagesResult, error) {
	folder = strings.TrimSpace(folder)
	if folder == "" {
		folder = "INBOX"
	}
	if limit <= 0 {
		limit = DefaultListPageSize
	}
	if limit > MaxListPageSize {
		limit = MaxListPageSize
	}

	var out *ListMessagesResult
	err := s.withAccountClient(ctx, userID, accountID, DefaultReadTimeout, func(_ *account.Account, c *imapclient.Client) error {
		sel, err := c.Select(folder, &goimap.SelectOptions{ReadOnly: true}).Wait()
		if err != nil {
			return fmt.Errorf("imap select %q: %w", folder, err)
		}

		changed := expectedUIDValidity != 0 && expectedUIDValidity != sel.UIDValidity
		res := &ListMessagesResult{
			FolderName:         folder,
			UIDValidity:        sel.UIDValidity,
			UIDValidityChanged: changed,
			TotalMessages:      sel.NumMessages,
			Messages:           make([]MessageHeader, 0),
		}

		if sel.NumMessages == 0 {
			out = res
			return nil
		}

		headerOpts := &goimap.FetchOptions{
			UID:           true,
			Flags:         true,
			Envelope:      true,
			RFC822Size:    true,
			InternalDate:  true,
			BodyStructure: &goimap.FetchItemBodyStructure{Extended: true},
		}

		var msgs []*imapclient.FetchMessageBuffer
		if beforeUID == 0 || changed {
			startSeq, endSeq := seqTailWindow(sel.NumMessages, uint32(limit))
			var seqSet goimap.SeqSet
			seqSet.AddRange(startSeq, endSeq)
			msgs, err = c.Fetch(seqSet, headerOpts).Collect()
			if err != nil {
				return fmt.Errorf("imap list messages: %w", err)
			}
			res.HasMore = startSeq > 1
		} else {
			// Use UID SEARCH to locate older messages before beforeUID for precise paging.
			var searchRange goimap.UIDSet
			if beforeUID > 1 {
				searchRange.AddRange(1, goimap.UID(beforeUID-1))
				allUIDs, sErr := listRangeUIDsBefore(c, searchRange, beforeUID)
				if sErr != nil {
					return fmt.Errorf("imap list older uids: %w", sErr)
				}
				sort.Slice(allUIDs, func(i, j int) bool { return allUIDs[i] < allUIDs[j] })
				if len(allUIDs) > limit {
					res.HasMore = true
					allUIDs = allUIDs[len(allUIDs)-limit:]
				}
				if len(allUIDs) > 0 {
					msgs, err = c.Fetch(goimap.UIDSetNum(allUIDs...), headerOpts).Collect()
					if err != nil {
						return fmt.Errorf("imap fetch page: %w", err)
					}
				}
			}
		}

		for _, m := range msgs {
			res.Messages = append(res.Messages, bufferToHeader(m, folder, sel.UIDValidity))
		}
		sortHeadersDesc(res.Messages)
		if len(res.Messages) > 0 {
			res.NextBeforeUID = res.Messages[len(res.Messages)-1].UID
		}
		out = res
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Service) GetMessageBody(ctx context.Context, userID, accountID uuid.UUID, folder string, expectedUIDValidity, uid uint32) (*MessageBodyResult, error) {
	if strings.TrimSpace(folder) == "" || uid == 0 {
		return nil, fmt.Errorf("%w: folder and uid are required", ErrValidation)
	}

	var out *MessageBodyResult
	err := s.withAccountClient(ctx, userID, accountID, DefaultReadTimeout, func(_ *account.Account, c *imapclient.Client) error {
		sel, err := c.Select(folder, &goimap.SelectOptions{ReadOnly: true}).Wait()
		if err != nil {
			return fmt.Errorf("imap select %q: %w", folder, err)
		}
		if expectedUIDValidity != 0 && expectedUIDValidity != sel.UIDValidity {
			return ErrUIDValidityChanged
		}

		uidSet := goimap.UIDSetNum(goimap.UID(uid))
		metaMsgs, err := c.Fetch(uidSet, &goimap.FetchOptions{
			UID:           true,
			Flags:         true,
			Envelope:      true,
			InternalDate:  true,
			BodyStructure: &goimap.FetchItemBodyStructure{Extended: true},
		}).Collect()
		if err != nil {
			return fmt.Errorf("imap fetch metadata: %w", err)
		}
		if len(metaMsgs) == 0 {
			return ErrMessageNotFound
		}
		meta := metaMsgs[0]

		res := &MessageBodyResult{
			UID:               uint32(meta.UID),
			UIDValidity:       sel.UIDValidity,
			FolderName:        folder,
			Flags:             flagsToStrings(meta.Flags),
			Date:              resolveMessageDate(meta).UnixMilli(),
			InlineAttachments: make([]mail.AttachmentMeta, 0),
			Attachments:       make([]mail.AttachmentMeta, 0),
		}
		if meta.Envelope != nil {
			res.MessageID = strings.TrimSpace(meta.Envelope.MessageID)
			res.InReplyTo = meta.Envelope.InReplyTo
			res.Subject = mail.DecodeHeader(meta.Envelope.Subject)
			res.From = convertAddresses(meta.Envelope.From)
			res.To = convertAddresses(meta.Envelope.To)
			res.CC = convertAddresses(meta.Envelope.Cc)
			res.ReplyTo = convertAddresses(meta.Envelope.ReplyTo)
		}

		summary := inspectBodyStructure(meta.BodyStructure)
		res.InlineAttachments = summary.toAttachmentMeta(summary.InlineAttachments)
		res.Attachments = summary.toAttachmentMeta(summary.Attachments)

		// Fetch only text/plain and text/html sections; skip large attachments.
		var sections []*goimap.FetchItemBodySection
		var textSec, htmlSec *goimap.FetchItemBodySection
		if summary.TextPart != nil {
			textSec = &goimap.FetchItemBodySection{Part: summary.TextPart.PartPath, Peek: true}
			sections = append(sections, textSec)
		}
		if summary.HTMLPart != nil {
			htmlSec = &goimap.FetchItemBodySection{Part: summary.HTMLPart.PartPath, Peek: true}
			sections = append(sections, htmlSec)
		}

		if len(sections) > 0 {
			bodyMsgs, err := c.Fetch(uidSet, &goimap.FetchOptions{BodySection: sections}).Collect()
			if err != nil {
				return fmt.Errorf("imap fetch body sections: %w", err)
			}
			if len(bodyMsgs) > 0 {
				bm := bodyMsgs[0]
				if textSec != nil {
					if raw := bm.FindBodySection(textSec); len(raw) > 0 {
						if decoded, decErr := mail.DecodeTextPart(raw, summary.TextPart.Encoding, summary.TextPart.Charset); decErr == nil {
							res.TextBody = decoded
						}
					}
				}
				if htmlSec != nil {
					if raw := bm.FindBodySection(htmlSec); len(raw) > 0 {
						if decoded, decErr := mail.DecodeTextPart(raw, summary.HTMLPart.Encoding, summary.HTMLPart.Charset); decErr == nil {
							res.HTMLBody = decoded
						}
					}
				}
			}
		} else if meta.BodyStructure == nil {
			// Rare fallback for servers that omit BODYSTRUCTURE: fetch the whole message, capped at 4MB.
			fullSec := &goimap.FetchItemBodySection{Peek: true, Partial: &goimap.SectionPartial{Offset: 0, Size: mail.MaxBodyPartBytes}}
			fullMsgs, err := c.Fetch(uidSet, &goimap.FetchOptions{BodySection: []*goimap.FetchItemBodySection{fullSec}}).Collect()
			if err == nil && len(fullMsgs) > 0 {
				if raw := fullMsgs[0].FindBodySection(fullSec); len(raw) > 0 {
					if parsed, pErr := mail.ParseMessage(strings.NewReader(string(raw))); pErr == nil {
						res.TextBody = parsed.TextBody
						res.HTMLBody = parsed.HTMLBody
						res.InlineAttachments = parsed.InlineAttachments
						res.Attachments = parsed.Attachments
					}
				}
			}
		}

		res.Snippet = mail.MakeSnippet(res.TextBody, res.HTMLBody, 160)
		out = res
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Service) ListAttachments(ctx context.Context, userID, accountID uuid.UUID, folder string, expectedUIDValidity, uid uint32) ([]mail.AttachmentMeta, []mail.AttachmentMeta, error) {
	if strings.TrimSpace(folder) == "" || uid == 0 {
		return nil, nil, fmt.Errorf("%w: folder and uid are required", ErrValidation)
	}
	var attachments, inline []mail.AttachmentMeta
	err := s.withAccountClient(ctx, userID, accountID, DefaultReadTimeout, func(_ *account.Account, c *imapclient.Client) error {
		sel, err := c.Select(folder, &goimap.SelectOptions{ReadOnly: true}).Wait()
		if err != nil {
			return fmt.Errorf("imap select %q: %w", folder, err)
		}
		if expectedUIDValidity != 0 && expectedUIDValidity != sel.UIDValidity {
			return ErrUIDValidityChanged
		}

		msgs, err := c.Fetch(goimap.UIDSetNum(goimap.UID(uid)), &goimap.FetchOptions{
			UID:           true,
			BodyStructure: &goimap.FetchItemBodyStructure{Extended: true},
		}).Collect()
		if err != nil {
			return fmt.Errorf("imap fetch bodystructure: %w", err)
		}
		if len(msgs) == 0 {
			return ErrMessageNotFound
		}
		sum := inspectBodyStructure(msgs[0].BodyStructure)
		attachments = sum.toAttachmentMeta(sum.Attachments)
		inline = sum.toAttachmentMeta(sum.InlineAttachments)
		return nil
	})
	return attachments, inline, err
}

// StreamAttachment writes a transfer-decoded IMAP attachment directly to the HTTP response without buffering the whole file.
func (s *Service) StreamAttachment(ctx context.Context, userID, accountID uuid.UUID, folder string, expectedUIDValidity, uid uint32, partID string, w http.ResponseWriter) error {
	if strings.TrimSpace(folder) == "" || uid == 0 {
		return fmt.Errorf("%w: folder and uid are required", ErrValidation)
	}
	partPath, err := parsePartPath(partID)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrValidation, err)
	}
	canonicalPartID := formatPartPath(partPath)

	return s.withAccountClient(ctx, userID, accountID, AttachmentStreamTimeout, func(_ *account.Account, c *imapclient.Client) error {
		sel, err := c.Select(folder, &goimap.SelectOptions{ReadOnly: true}).Wait()
		if err != nil {
			return fmt.Errorf("imap select %q: %w", folder, err)
		}
		if expectedUIDValidity != 0 && expectedUIDValidity != sel.UIDValidity {
			return ErrUIDValidityChanged
		}

		uidSet := goimap.UIDSetNum(goimap.UID(uid))
		metaMsgs, err := c.Fetch(uidSet, &goimap.FetchOptions{
			UID:           true,
			BodyStructure: &goimap.FetchItemBodyStructure{Extended: true},
		}).Collect()
		if err != nil {
			return fmt.Errorf("imap fetch bodystructure: %w", err)
		}
		if len(metaMsgs) == 0 {
			return ErrMessageNotFound
		}

		sum := inspectBodyStructure(metaMsgs[0].BodyStructure)
		part, ok := sum.ByPartID[canonicalPartID]
		if !ok {
			return ErrPartNotFound
		}
		// Base64 expands payload size by about 4/3; use that to reject oversized attachments early.
		estimatedRawLimit := mail.MaxAttachmentDownloadBytes * 4 / 3
		if part.Size > estimatedRawLimit && part.Encoding == "base64" {
			return ErrAttachmentTooLarge
		}
		if part.Size > mail.MaxAttachmentDownloadBytes && part.Encoding != "base64" {
			return ErrAttachmentTooLarge
		}

		sec := &goimap.FetchItemBodySection{Part: partPath, Peek: true}
		fetchCmd := c.Fetch(uidSet, &goimap.FetchOptions{
			BodySection: []*goimap.FetchItemBodySection{sec},
		})
		defer fetchCmd.Close()

		msg := fetchCmd.Next()
		if msg == nil {
			return ErrMessageNotFound
		}

		streamed := false
		for {
			item := msg.Next()
			if item == nil {
				break
			}
			bs, ok := item.(imapclient.FetchItemDataBodySection)
			if !ok {
				continue
			}

			ct := part.ContentType
			if ct == "" || part.Dangerous {
				// Force dangerous types (html/svg/js/exe) to octet-stream so browsers do not sniff and execute them.
				ct = "application/octet-stream"
			}
			w.Header().Set("Content-Type", ct)
			w.Header().Set("Content-Disposition", mail.ContentDispositionAttachment(part.Filename))
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("Cache-Control", "no-store")
			if part.Dangerous {
				w.Header().Set("X-Mgl-Attachment-Dangerous", "true")
			}
			w.WriteHeader(http.StatusOK)

			decoded := mail.WrapTransferDecoder(part.Encoding, bs.Literal)
			limited := io.LimitReader(decoded, mail.MaxAttachmentDownloadBytes+1)
			written, copyErr := io.Copy(w, limited)
			if copyErr != nil {
				return copyErr
			}
			if written > mail.MaxAttachmentDownloadBytes {
				return ErrAttachmentTooLarge
			}
			streamed = true
		}

		if err := fetchCmd.Close(); err != nil {
			return err
		}
		if !streamed {
			return ErrPartNotFound
		}
		return nil
	})
}

func (s *Service) BatchAction(ctx context.Context, userID, accountID uuid.UUID, in BatchActionInput) error {
	folder := strings.TrimSpace(in.Folder)
	if folder == "" || len(in.UIDs) == 0 {
		return fmt.Errorf("%w: folder and uids are required", ErrValidation)
	}
	if len(in.UIDs) > 200 {
		return fmt.Errorf("%w: too many uids in single batch (max 200)", ErrValidation)
	}
	action := strings.ToLower(strings.TrimSpace(in.Action))
	switch action {
	case "read", "unread", "star", "unstar", "move", "trash", "expunge":
	default:
		return fmt.Errorf("%w: unsupported action %q", ErrValidation, in.Action)
	}
	if action == "move" && strings.TrimSpace(in.TargetFolder) == "" {
		return fmt.Errorf("%w: target_folder is required for move", ErrValidation)
	}

	uids := make([]goimap.UID, 0, len(in.UIDs))
	for _, u := range in.UIDs {
		if u > 0 {
			uids = append(uids, goimap.UID(u))
		}
	}
	if len(uids) == 0 {
		return fmt.Errorf("%w: no valid uids", ErrValidation)
	}
	uidSet := goimap.UIDSetNum(uids...)

	err := s.withAccountClient(ctx, userID, accountID, DefaultReadTimeout, func(_ *account.Account, c *imapclient.Client) error {
		var targetFolder string
		if action == "trash" {
			trash, err := findTrashFolder(c)
			if err != nil {
				return err
			}
			targetFolder = trash
		} else if action == "move" {
			targetFolder = strings.TrimSpace(in.TargetFolder)
		}

		sel, err := c.Select(folder, &goimap.SelectOptions{ReadOnly: false}).Wait()
		if err != nil {
			return fmt.Errorf("imap select %q: %w", folder, err)
		}
		if in.UIDValidity != 0 && in.UIDValidity != sel.UIDValidity {
			return ErrUIDValidityChanged
		}

		switch action {
		case "read":
			return c.Store(uidSet, &goimap.StoreFlags{Op: goimap.StoreFlagsAdd, Silent: true, Flags: []goimap.Flag{goimap.FlagSeen}}, nil).Close()
		case "unread":
			return c.Store(uidSet, &goimap.StoreFlags{Op: goimap.StoreFlagsDel, Silent: true, Flags: []goimap.Flag{goimap.FlagSeen}}, nil).Close()
		case "star":
			return c.Store(uidSet, &goimap.StoreFlags{Op: goimap.StoreFlagsAdd, Silent: true, Flags: []goimap.Flag{goimap.FlagFlagged}}, nil).Close()
		case "unstar":
			return c.Store(uidSet, &goimap.StoreFlags{Op: goimap.StoreFlagsDel, Silent: true, Flags: []goimap.Flag{goimap.FlagFlagged}}, nil).Close()
		case "move", "trash":
			if strings.EqualFold(folder, targetFolder) {
				return nil
			}
			return moveOrCopyDelete(c, uidSet, targetFolder)
		case "expunge":
			if err := c.Store(uidSet, &goimap.StoreFlags{Op: goimap.StoreFlagsAdd, Silent: true, Flags: []goimap.Flag{goimap.FlagDeleted}}, nil).Close(); err != nil {
				return err
			}
			return expungeUIDs(c, uidSet)
		default:
			return nil
		}
	})
	if err != nil {
		return err
	}
	s.emitter.Emit(userID, accountID, ws.EventMessageUpdated, map[string]any{
		"folder":       folder,
		"uid_validity": in.UIDValidity,
		"uids":         in.UIDs,
		"action":       action,
	})
	return nil
}

func findTrashFolder(c *imapclient.Client) (string, error) {
	items, err := c.List("", "*", nil).Collect()
	if err != nil {
		return "", fmt.Errorf("imap list for trash: %w", err)
	}
	for _, item := range items {
		if isSelectable(item.Attrs) && classifyFolderRole(item.Mailbox, item.Delim, item.Attrs) == "trash" {
			return item.Mailbox, nil
		}
	}
	return "", fmt.Errorf("%w: trash folder not found on mail provider", ErrValidation)
}

func moveOrCopyDelete(c *imapclient.Client, uidSet goimap.UIDSet, targetFolder string) error {
	if c.Caps().Has(goimap.CapMove) {
		if _, err := c.Move(uidSet, targetFolder).Wait(); err != nil {
			return fmt.Errorf("imap move: %w", err)
		}
		return nil
	}
	if _, err := c.Copy(uidSet, targetFolder).Wait(); err != nil {
		return fmt.Errorf("imap copy fallback: %w", err)
	}
	if err := c.Store(uidSet, &goimap.StoreFlags{Op: goimap.StoreFlagsAdd, Silent: true, Flags: []goimap.Flag{goimap.FlagDeleted}}, nil).Close(); err != nil {
		return err
	}
	return expungeUIDs(c, uidSet)
}

func expungeUIDs(c *imapclient.Client, uidSet goimap.UIDSet) error {
	if c.Caps().Has(goimap.CapUIDPlus) {
		return c.UIDExpunge(uidSet).Close()
	}
	return c.Expunge().Close()
}

func seqTailWindow(total, limit uint32) (uint32, uint32) {
	if total == 0 {
		return 0, 0
	}
	if limit == 0 || limit >= total {
		return 1, total
	}
	return total - limit + 1, total
}

func bufferToHeader(m *imapclient.FetchMessageBuffer, folder string, uidValidity uint32) MessageHeader {
	sum := inspectBodyStructure(m.BodyStructure)
	h := MessageHeader{
		UID:            uint32(m.UID),
		UIDValidity:    uidValidity,
		FolderName:     folder,
		Date:           resolveMessageDate(m).UnixMilli(),
		Size:           m.RFC822Size,
		Flags:          flagsToStrings(m.Flags),
		HasAttachments: sum.hasAttachments(),
		From:           make([]AddressInfo, 0),
		To:             make([]AddressInfo, 0),
	}
	if m.Envelope != nil {
		h.MessageID = strings.TrimSpace(m.Envelope.MessageID)
		h.Subject = mail.DecodeHeader(m.Envelope.Subject)
		h.From = convertAddresses(m.Envelope.From)
		h.To = convertAddresses(m.Envelope.To)
		h.CC = convertAddresses(m.Envelope.Cc)
	}
	return h
}

func resolveMessageDate(m *imapclient.FetchMessageBuffer) time.Time {
	if m.Envelope != nil && !m.Envelope.Date.IsZero() {
		return m.Envelope.Date
	}
	if !m.InternalDate.IsZero() {
		return m.InternalDate
	}
	return time.Now()
}

func convertAddresses(list []goimap.Address) []AddressInfo {
	out := make([]AddressInfo, 0, len(list))
	for _, a := range list {
		addr := strings.TrimSpace(a.Addr())
		if addr == "" || addr == "@" {
			continue
		}
		out = append(out, AddressInfo{
			Name:    mail.DecodeHeader(a.Name),
			Address: addr,
		})
	}
	return out
}

func flagsToStrings(flags []goimap.Flag) []string {
	out := make([]string, 0, len(flags))
	for _, f := range flags {
		out = append(out, string(f))
	}
	return out
}

func sortHeadersDesc(list []MessageHeader) {
	sort.Slice(list, func(i, j int) bool {
		if list[i].Date != list[j].Date {
			return list[i].Date > list[j].Date
		}
		return list[i].UID > list[j].UID
	})
}

func (s *Service) SearchMessages(
	ctx context.Context,
	userID, accountID uuid.UUID,
	folder, query string,
	unreadOnly, starredOnly bool,
	limit int,
) (*SearchMessagesResult, error) {
	folder = strings.TrimSpace(folder)
	if folder == "" {
		folder = "INBOX"
	}
	query = strings.TrimSpace(query)
	if query == "" && !unreadOnly && !starredOnly {
		return nil, fmt.Errorf("%w: query or filter is required", ErrValidation)
	}
	if limit <= 0 {
		limit = DefaultListPageSize
	}
	if limit > MaxListPageSize {
		limit = MaxListPageSize
	}

	var out *SearchMessagesResult
	err := s.withAccountClient(ctx, userID, accountID, DefaultReadTimeout, func(_ *account.Account, c *imapclient.Client) error {
		sel, err := c.Select(folder, &goimap.SelectOptions{ReadOnly: true}).Wait()
		if err != nil {
			return fmt.Errorf("imap select %q: %w", folder, err)
		}

		res := &SearchMessagesResult{
			FolderName:  folder,
			UIDValidity: sel.UIDValidity,
			Query:       query,
			Messages:    make([]MessageHeader, 0),
		}
		if sel.NumMessages == 0 {
			out = res
			return nil
		}

		headerOpts := &goimap.FetchOptions{
			UID:           true,
			Flags:         true,
			Envelope:      true,
			RFC822Size:    true,
			InternalDate:  true,
			BodyStructure: &goimap.FetchItemBodyStructure{Extended: true},
		}

		allUIDs, sErr := runIMAPSearch(c, query, unreadOnly, starredOnly)
		if sErr != nil {
			if !isIMAPCommandError(sErr) {
				return fmt.Errorf("imap uid search: %w", sErr)
			}
			// 邮局未实现 UID SEARCH 参数（如新浪 IMAP 返回 BAD）：降级扫描最近窗口邮件头并在服务端过滤
			startSeq, endSeq := seqTailWindow(sel.NumMessages, SearchFallbackScanLimit)
			var seqSet goimap.SeqSet
			seqSet.AddRange(startSeq, endSeq)
			scanned, fErr := c.Fetch(seqSet, headerOpts).Collect()
			if fErr != nil {
				return fmt.Errorf("imap fallback search fetch: %w", fErr)
			}
			matched := make([]MessageHeader, 0)
			for _, m := range scanned {
				hdr := bufferToHeader(m, folder, sel.UIDValidity)
				if matchesSearchHeader(hdr, query, unreadOnly, starredOnly) {
					matched = append(matched, hdr)
				}
			}
			sortHeadersDesc(matched)
			res.Fallback = true
			res.TotalMatched = len(matched)
			if len(matched) > limit {
				matched = matched[:limit]
			}
			res.Messages = matched
			out = res
			return nil
		}

		res.TotalMatched = len(allUIDs)
		if len(allUIDs) == 0 {
			out = res
			return nil
		}

		sort.Slice(allUIDs, func(i, j int) bool { return allUIDs[i] < allUIDs[j] })
		if len(allUIDs) > limit {
			allUIDs = allUIDs[len(allUIDs)-limit:]
		}

		msgs, err := c.Fetch(goimap.UIDSetNum(allUIDs...), headerOpts).Collect()
		if err != nil {
			return fmt.Errorf("imap fetch search results: %w", err)
		}
		for _, m := range msgs {
			res.Messages = append(res.Messages, bufferToHeader(m, folder, sel.UIDValidity))
		}
		sortHeadersDesc(res.Messages)
		out = res
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func filterUIDsAtLeast(uids []goimap.UID, minUID uint32) []uint32 {
	out := make([]uint32, 0, len(uids))
	for _, u := range uids {
		v := uint32(u)
		if v >= minUID {
			out = append(out, v)
		}
	}
	return out
}

func runIMAPSearch(c *imapclient.Client, query string, unreadOnly, starredOnly bool) ([]goimap.UID, error) {
	base := func() *goimap.SearchCriteria {
		cr := &goimap.SearchCriteria{}
		if unreadOnly {
			cr.NotFlag = append(cr.NotFlag, goimap.FlagSeen)
		}
		if starredOnly {
			cr.Flag = append(cr.Flag, goimap.FlagFlagged)
		}
		return cr
	}

	if query == "" {
		sd, err := c.UIDSearch(base(), nil).Wait()
		if err != nil {
			return nil, err
		}
		return sd.AllUIDs(), nil
	}

	attempts := []*goimap.SearchCriteria{
		func() *goimap.SearchCriteria {
			cr := base()
			cr.Text = []string{query}
			return cr
		}(),
		func() *goimap.SearchCriteria {
			cr := base()
			cr.Header = []goimap.SearchCriteriaHeaderField{{Key: "Subject", Value: query}}
			return cr
		}(),
		func() *goimap.SearchCriteria {
			cr := base()
			cr.Body = []string{query}
			return cr
		}(),
	}

	var lastErr error
	for _, cr := range attempts {
		sd, err := c.UIDSearch(cr, nil).Wait()
		if err == nil {
			return sd.AllUIDs(), nil
		}
		lastErr = err
		if !isIMAPCommandError(err) {
			return nil, err
		}
	}
	return nil, lastErr
}

func listRangeUIDs(c *imapclient.Client, uidRange goimap.UIDSet, minUID uint32) ([]uint32, error) {
	if sd, err := c.UIDSearch(&goimap.SearchCriteria{UID: []goimap.UIDSet{uidRange}}, nil).Wait(); err == nil {
		return filterUIDsAtLeast(sd.AllUIDs(), minUID), nil
	} else if !isIMAPCommandError(err) {
		return nil, err
	}
	msgs, err := c.Fetch(uidRange, &goimap.FetchOptions{UID: true}).Collect()
	if err != nil {
		return nil, err
	}
	out := make([]uint32, 0, len(msgs))
	for _, m := range msgs {
		if u := uint32(m.UID); u >= minUID {
			out = append(out, u)
		}
	}
	return out, nil
}

func listRangeUIDsBefore(c *imapclient.Client, uidRange goimap.UIDSet, beforeUID uint32) ([]goimap.UID, error) {
	if sd, err := c.UIDSearch(&goimap.SearchCriteria{UID: []goimap.UIDSet{uidRange}}, nil).Wait(); err == nil {
		raw := sd.AllUIDs()
		out := make([]goimap.UID, 0, len(raw))
		for _, u := range raw {
			if uint32(u) < beforeUID {
				out = append(out, u)
			}
		}
		return out, nil
	} else if !isIMAPCommandError(err) {
		return nil, err
	}
	msgs, err := c.Fetch(uidRange, &goimap.FetchOptions{UID: true}).Collect()
	if err != nil {
		return nil, err
	}
	out := make([]goimap.UID, 0, len(msgs))
	for _, m := range msgs {
		if uint32(m.UID) > 0 && uint32(m.UID) < beforeUID {
			out = append(out, m.UID)
		}
	}
	return out, nil
}

func isIMAPCommandError(err error) bool {
	var imapErr *goimap.Error
	return errors.As(err, &imapErr)
}

func hasIMAPFlag(flags []string, target string) bool {
	for _, f := range flags {
		if strings.EqualFold(f, target) {
			return true
		}
	}
	return false
}

func foldSearchText(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	for _, r := range raw {
		switch r {
		case '\u180B', '\u180C', '\u180D', '\u180E', '\u200B', '\u200C', '\u200D', '\uFEFF':
			continue
		default:
			b.WriteRune(r)
		}
	}
	return strings.ToLower(strings.TrimSpace(b.String()))
}

func matchesSearchHeader(h MessageHeader, query string, unreadOnly, starredOnly bool) bool {
	if unreadOnly && hasIMAPFlag(h.Flags, `\Seen`) {
		return false
	}
	if starredOnly && !hasIMAPFlag(h.Flags, `\Flagged`) {
		return false
	}
	foldedQuery := foldSearchText(query)
	if foldedQuery == "" {
		return true
	}
	tokens := strings.Fields(foldedQuery)
	if len(tokens) == 0 {
		return true
	}

	var hay strings.Builder
	hay.WriteString(h.Subject)
	for _, list := range [][]AddressInfo{h.From, h.To, h.CC} {
		for _, a := range list {
			hay.WriteByte(' ')
			hay.WriteString(a.Name)
			hay.WriteByte(' ')
			hay.WriteString(a.Address)
		}
	}
	combined := foldSearchText(hay.String())
	for _, tok := range tokens {
		if !strings.Contains(combined, tok) {
			return false
		}
	}
	return true
}
