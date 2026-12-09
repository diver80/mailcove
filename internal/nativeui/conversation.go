package nativeui

import (
	"context"

	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/triage"
)

// Conversations in the reading pane: the open mail in its place, newer mails of the same
// conversation above it and older ones below – newest on top – each folded to sender, date and
// the start of its text until clicked.

// convItem is a conversation mail unfolded in the reading pane.
type convItem struct {
	detail  *backend.MessageDetail
	body    readerBody
	loading bool
	err     string
}

type conversationUI struct {
	forID string // the open mail the conversation belongs to
	conv  *backend.Conversation
	open  map[string]*convItem
	seq   int
}

// maxThreadForAI bounds the mails of a conversation sent along with an AI action.
const maxThreadForAI = 20

// loadConversation loads the conversation of the open mail (UI thread). Reloading the same mail
// keeps unfolded mails unfolded.
func (a *App) loadConversation(ctx context.Context, id string) {
	if a.conversation.forID != id {
		a.conversation = conversationUI{forID: id, open: map[string]*convItem{}, seq: a.conversation.seq}
	}
	bc, err := a.client()
	if err != nil {
		return
	}
	a.conversation.seq++
	seq := a.conversation.seq
	go func() {
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		conv, err := bc.Conversation(c, id, 100)
		a.emitUpdate(func() {
			if err != nil || a.conversation.forID != id || a.conversation.seq != seq {
				return
			}
			a.conversation.conv = &conv
		})
	}()
}

// conversationSplit returns the other mails of the open mail's conversation: newer and older
// ones, both newest first.
func (a *App) conversationSplit(msg *backend.MessageDetail) (newer, older []backend.ConversationMessage) {
	conv := a.conversation.conv
	if conv == nil || a.conversation.forID != msg.ID || len(conv.Messages) < 2 {
		return nil, nil
	}
	pos := -1
	for i, m := range conv.Messages {
		if m.ID == msg.ID || (msg.MessageID != "" && m.MessageID == msg.MessageID) {
			pos = i
			break
		}
	}
	for i, m := range conv.Messages {
		switch {
		case i == pos:
		case pos >= 0 && i < pos:
			newer = append(newer, m)
		default:
			older = append(older, m)
		}
	}
	return newer, older
}

// toggleConversationMail unfolds or folds one mail of the conversation (UI thread). Unfolding
// is reading it: it is decrypted for the pane and marked read as set.
func (a *App) toggleConversationMail(ctx context.Context, m backend.ConversationMessage) {
	if it, ok := a.conversation.open[m.ID]; ok {
		if !it.loading {
			delete(a.conversation.open, m.ID)
		}
		return
	}
	bc, err := a.client()
	if err != nil {
		return
	}
	it := &convItem{loading: true}
	a.conversation.open[m.ID] = it
	forID := a.conversation.forID
	go func() {
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		detail, err := bc.MessageWithOptions(c, m.ID, backend.MessageOptions{Format: "both", Decrypt: true})
		var body readerBody
		if err == nil {
			body = buildReaderBody(&detail)
		}
		a.emitUpdate(func() {
			if a.conversation.forID != forID {
				return
			}
			it.loading = false
			if err != nil {
				it.err = a.errText(err)
				return
			}
			it.detail, it.body = &detail, body
			if detail.Unread && a.cfg.App.MarkRead != "never" && !a.readOnly && a.cfg.Mailbox.CanWrite(detail.AccountID) {
				a.markReadSilently(ctx, detail.ID)
				detail.Unread, detail.Read = false, true
				a.markConversationRead(detail.ID)
			}
		})
	}()
}

func (a *App) markConversationRead(id string) {
	if conv := a.conversation.conv; conv != nil {
		for i := range conv.Messages {
			if conv.Messages[i].ID == id {
				conv.Messages[i].Unread, conv.Messages[i].Read = false, true
			}
		}
	}
}

// renderConversationGroup draws folded/unfolded conversation mails (UI thread).
func (a *App) renderConversationGroup(key, title string, msgs []backend.ConversationMessage) {
	if len(msgs) == 0 {
		return
	}

	ui.Column().Key("conv-"+key).Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
			ui.Icon(iconThread).Style(s.Width(13), s.Height(13), s.TextColor(s.Palette.TextMuted))
			ui.Text(title).Style(s.FontSize(11.5), s.FontWeight(s.Bold), s.TextColor(s.Palette.TextMuted))
		})
		for _, m := range msgs {
			a.renderConversationMail(m)
		}
	})
}

func (a *App) renderConversationMail(m backend.ConversationMessage) {
	it := a.conversation.open[m.ID]
	ui.Column().Key("conv-mail-"+m.ID).Style(s.Width(s.Fill), s.Radius(8), s.BorderWidth(1), s.BorderColor(s.Palette.Border)).Children(func() {
		head := ui.ButtonBase().Key("conv-head-"+m.ID).Style(s.Width(s.Fill), s.Padding(7, 10), s.Radius(8)).
			Label(a.tr("Mail auf- oder zuklappen", "Unfold or fold the email"))
		head.Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
					if m.Unread {
						statusDot(s.Palette.Accent, 6)
					}
					fromAttrs := []s.Attr{s.FontSize(12), s.Grow(1), s.MinWidth(0), s.SingleLine(true)}
					if m.Unread {
						fromAttrs = append(fromAttrs, s.FontWeight(s.Bold))
					}
					ui.Text(shortSender(m.From)).Style(fromAttrs...)
					if m.Folder != "" && !strings.EqualFold(m.Folder, "INBOX") {
						miniTag(m.Folder, s.Palette.TextMuted, s.Palette.Surface)
					}
					ui.Text(formatRelTimeLang(m.Date, a.uiLang())).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
				})
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if it == nil && m.Snippet != "" {
					ui.Text(m.Snippet).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.MaxLines(2))
				}
			})
		})
		head.OnClick(func() {
			defer a.notifyUI()
			a.toggleConversationMail(context.Background(), m)
		})
		if it == nil {
			return
		}
		ui.Column().Style(s.Width(s.Fill), s.Padding(4, 12, 10, 12), s.Gap(6)).Children(func() {
			// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			switch {
			case it.loading:
				ui.Spinner()
			case it.err != "":
				ui.Text(it.err).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
			case it.detail != nil:
				md := it.body.Markdown
				if strings.TrimSpace(md) == "" {
					ui.Text(a.tr("(Kein Textinhalt)", "(No text content)")).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
				} else {
					a.renderBodyMarkdown("conv-body-"+m.ID, md, it.body.MarkdownSig)
				}
				ui.Row().Style(s.Gap(6)).Children(func() {
					ui.Button(a.tr("Öffnen", "Open")).Key("conv-open-" + m.ID).OnClick(func() {
						a.SelectMessage(context.Background(), m.ID)
					})
				})
			}
		})
	})
}

// threadForAI returns the open mail's conversation in reading order for an AI action (nil when
// the mail stands alone). Runs off the UI thread.
func threadForAI(ctx context.Context, bc *backend.Client, id string, convSize int) []triage.MessageInput {
	if bc == nil || convSize < 2 {
		return nil
	}
	c, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	msgs, err := bc.MessageThread(c, id, maxThreadForAI)
	if err != nil || len(msgs) < 2 {
		return nil
	}
	return msgs
}

// conversationSize is how many mails the open mail's conversation holds (0 = unknown).
func (a *App) conversationSize(id string) int {
	if conv := a.conversation.conv; conv != nil && a.conversation.forID == id {
		return len(conv.Messages)
	}
	return 0
}

// threadBadge shows how many mails a list row's conversation holds.
func threadBadge(n int) {
	ui.Row().Style(s.Gap(2), s.Align(s.Center), s.NoShrink(true)).Children(func() {
		ui.Icon(iconThread).Style(s.Width(11), s.Height(11), s.TextColor(s.Palette.TextMuted))
		ui.Textf("%d", n).Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted))
	})
}
