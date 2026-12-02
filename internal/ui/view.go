package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/devgianlu/go-librespot/daemon"

	"github.com/Nikkoro/spotui/internal/cover"
)

// View renders the whole screen.
func (m Model) View() string {
	if m.width == 0 {
		return ""
	}
	viewStart := time.Now()
	w := m.width - 4 // app padding
	if m.frame != nil {
		m.frame.imgs = m.frame.imgs[:0]
	}

	header := m.viewHeader(w)
	footer := m.viewFooter(w)

	// Where things land on screen, for the mouse. View works on a copy, so
	// this is written through a pointer the real model shares.
	if m.hits != nil {
		*m.hits = hitMap{bodyTop: 1 + lipgloss.Height(header) + 1}
	}

	var body string
	switch m.phase {
	case phaseConnecting:
		body = m.centre(w, m.bodyHeight(header, footer, ""), m.viewConnecting())
	case phaseAuth:
		body = m.centre(w, m.bodyHeight(header, footer, ""), m.viewAuth())
	case phaseFatal:
		body = m.centre(w, m.bodyHeight(header, footer, ""), m.viewFatal())
	default:
		if m.overlay != overlayNone {
			body = m.viewOverlay(w, m.bodyHeight(header, footer, ""))
		} else if m.page == pageNowPlaying && m.track != nil && m.npLayout() != npClassic {
			h := m.bodyHeight(header, footer, "")
			body = lipgloss.NewStyle().Width(w).Height(h).MaxHeight(h).Render(m.viewNowPlayingLayout(w, h))
		} else if m.page == pageNowPlaying {
			card, ok := "", false
			if m.imagesOn() {
				card, ok = m.viewNowPlayingImage(w)
			}
			if !ok {
				card = m.viewNowPlaying(w)
			}
			body = m.centre(w, m.bodyHeight(header, footer, ""), card)
		} else {
			bar := m.viewPlayerBar(w)
			h := m.bodyHeight(header, footer, bar)
			if m.hits != nil && m.hits.progressW > 0 {
				// rule, title, album, then the progress line
				m.hits.progressY = m.hits.bodyTop + h + m.hits.barRow
			}
			body = lipgloss.NewStyle().Height(h).MaxHeight(h).Render(m.viewPage(w, h)) + "\n" + bar
		}
	}

	out := m.theme.app.Render(lipgloss.JoinVertical(lipgloss.Left, header, "", body, footer))
	if m.hits != nil && m.phase == phaseReady && m.overlay == overlayNone && m.page == pageNowPlaying {
		m.hits.locateBar(out)
	}
	out = m.withShaderStrip(out)
	if m.frames != nil && m.shaderActive() {
		m.frames.viewTook(time.Since(viewStart))
	}
	if m.img != nil && m.frame != nil {
		out = m.img.Update(out, m.frame.imgs)
	}
	return out
}

func (m Model) bodyHeight(header, footer, bar string) int {
	h := m.height - 2 /* padding */ - lipgloss.Height(header) - 1 /* gap */ - lipgloss.Height(footer)
	if bar != "" {
		h -= lipgloss.Height(bar) + 1
	}
	return max(h, 1)
}

func (m Model) centre(w, h int, s string) string {
	return lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, s)
}

// --- chrome ---

func (m Model) viewHeader(w int) string {
	left := m.theme.pill.Render("♫ spotui")

	if m.phase == phaseReady {
		var tabs []string
		for i, name := range pageNames {
			p := page(i)
			active := m.page == p || (p == pageLibrary && m.page == pageContext)
			label := m.theme.dim.Render(itoa(i+1)+" ") + name
			if active {
				tabs = append(tabs, m.theme.title.Render(itoa(i+1)+" "+name))
			} else {
				tabs = append(tabs, m.theme.text.Faint(true).Render(label))
			}
		}
		left += "  " + strings.Join(tabs, m.theme.dim.Render("   "))
	} else {
		left += m.theme.dim.Render("  " + m.cfg.DeviceName)
	}

	var state string
	switch m.phase {
	case phaseReady:
		state = m.theme.accentTxt.Render("●") + m.theme.dim.Render(" "+m.cfg.DeviceName)
		if m.updateTag != "" {
			state = m.theme.accentTxt.Render("↑ "+m.updateTag) + "   " + state
		}
		if s := m.sleepLabel(); s != "" {
			state = m.theme.accentTxt.Render(s) + "   " + state
		}
	case phaseAuth:
		state = m.theme.dim.Render("○ waiting for login")
	case phaseFatal:
		state = m.theme.errorTxt.Render("✕ stopped")
	default:
		state = m.theme.dim.Render("○ connecting")
	}

	gap := w - lipgloss.Width(left) - lipgloss.Width(state)
	if gap < 2 && m.phase == phaseReady {
		state = m.theme.accentTxt.Render("●")
		gap = w - lipgloss.Width(left) - 1
	}
	if gap < 1 {
		return left
	}
	return left + strings.Repeat(" ", gap) + state
}

func (m Model) viewFooter(w int) string {
	if m.asking.active {
		return m.viewAsk(w)
	}
	if m.inputting {
		return m.theme.dim.Render("Paste a Spotify link or URI · ") +
			m.theme.key.Render("enter") + m.theme.dim.Render(" play · ") +
			m.theme.key.Render("esc") + m.theme.dim.Render(" cancel") + "\n" +
			m.input.View()
	}

	if m.flash != "" && time.Now().Before(m.flashUntil) {
		st := m.theme.accentTxt
		if m.flashErr {
			st = m.theme.errorTxt
		}
		return ansi.Truncate(st.Render(m.flash), w, "…")
	}

	var keys [][2]string
	switch {
	case m.overlay == overlayDevices:
		keys = [][2]string{{"↑↓", "move"}, {"enter", "move playback"}, {"esc", "close"}}
	case m.overlay == overlayPalette:
		keys = [][2]string{{"type", "find"}, {"↑↓", "choose"}, {"enter", "run"}, {"esc", "close"}}
	case m.overlay == overlayPlaylists:
		keys = [][2]string{{"type", "filter"}, {"enter", "add"}, {"esc", "close"}}
	case m.overlay == overlayDj:
		keys = [][2]string{{"enter", "ask"}, {"↑↓", "suggestions"}, {"esc", "close"}}
	case m.overlay == overlaySettings:
		keys = [][2]string{{"↑↓", "choose"}, {"←→", "change"}, {"enter", "toggle / edit"}, {"esc", "close"}}
	case m.overlay == overlayHelp:
		keys = [][2]string{{"esc", "close"}}
	case m.phase == phaseAuth:
		keys = [][2]string{{"o", "open link"}, {"q", "quit"}}
	case m.phase != phaseReady:
		keys = [][2]string{{"q", "quit"}}
	case m.page == pageNowPlaying && m.npFocused(npFocusNext):
		keys = [][2]string{{"↑↓", "choose"}, {"enter", "play it"}, {"tab", "next section"}, {"esc", "back"},
			{"space", "play"}, {"n/p", "next/prev"}, {"q", "quit"}}
	case m.page == pageNowPlaying && m.npFocused(npFocusLyrics):
		keys = [][2]string{{"< >", "sync offset"}, {"0", "reset"}, {"tab", "next section"}, {"esc", "back"},
			{"space", "play"}, {"n/p", "next/prev"}, {"q", "quit"}}
	case m.page == pageNowPlaying:
		keys = [][2]string{
			{"space", "play"}, {"n/p", "next/prev"}, {"←→", "seek"}, {"+/-", "vol"},
			{"s", "shuffle"}, {"r", "repeat"}, {"f", "like"}, {"D", "DJ"}, {"L", "layout"}, {"tab", "sections"}, {",", "settings"}, {"ctrl+k", "commands"}, {"?", "help"}, {"q", "quit"},
		}
	case m.page == pageLyrics:
		keys = [][2]string{{"< >", "sync offset"}, {"0", "reset"}, {"↑↓", "scroll (plain)"},
			{"space", "play"}, {"n/p", "next/prev"}, {"q", "quit"}}
	case m.page == pageSearch && m.search.input.Focused():
		keys = [][2]string{{"enter", "search"}, {"esc", "results"}}
	default:
		keys = [][2]string{
			{"↑↓", "move"}, {"enter", "open/play"}, {"a", "queue"}, {"/", "filter"},
		}
		if m.page == pageLibrary || m.page == pageSearch {
			keys = append(keys, [2]string{"tab", "section"})
		}
		if m.page == pageContext {
			keys = append(keys, [2]string{"esc", "back"})
			if cp := m.ctxPage; cp != nil && cp.editable {
				keys = append(keys, [2]string{"x", "remove"}, [2]string{"J/K", "move"})
			}
			if cp := m.ctxPage; cp != nil && isShow(cp.uri) {
				keys = append(keys, [2]string{"m", "played"}, [2]string{"f", "save"})
			}
		}
		if m.page == pageQueue {
			keys = append(keys, [2]string{"x", "remove"}, [2]string{"J/K", "move"}, [2]string{"X", "clear"})
		}
		if m.page == pageLibrary && m.lib.tab == libPlaylists {
			keys = append(keys, [2]string{"N", "new"}, [2]string{"e", "rename"}, [2]string{"X", "delete"})
		}
		keys = append(keys, [][2]string{{"space", "play"}, {"ctrl+k", "commands"}, {"?", "help"}, {"q", "quit"}}...)
	}

	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, m.theme.key.Render(k[0])+" "+m.theme.dim.Render(k[1]))
	}
	return ansi.Truncate(strings.Join(parts, m.theme.dim.Render("  ")), w, "…")
}

// viewPlayerBar is the compact player under list pages.
func (m Model) viewPlayerBar(w int) string {
	if bar, ok := m.viewPlayerBarImage(w); ok {
		return bar
	}
	rule := lipgloss.NewStyle().Foreground(colTrack).Render(strings.Repeat("─", w))

	art := ""
	if m.coverMini != nil {
		art = m.coverMini.Render() + "  "
	} else {
		art = m.theme.dim.Render(strings.Repeat("░", miniCoverPx)+"\n"+strings.Repeat("░", miniCoverPx)+"\n"+
			strings.Repeat("░", miniCoverPx)+"\n"+strings.Repeat("░", miniCoverPx)) + "  "
	}
	infoW := max(w-lipgloss.Width(art), 20)

	if m.track == nil {
		return rule + "\n" + lipgloss.JoinHorizontal(lipgloss.Top, art,
			m.theme.dim.Render("Nothing playing · pick a track or select \""+m.cfg.DeviceName+"\" in Spotify Connect")) + "\n"
	}
	t := m.track

	line1 := ansi.Truncate(m.barTitle(t), infoW, "…")
	album := ansi.Truncate(m.theme.album.Render(t.AlbumName), infoW, "…")
	line2 := m.barProgress(infoW, lipgloss.Width(art))
	line4 := m.modeBadges() + m.theme.dim.Render("   ") + m.volumeBar(min(infoW-24, 30))
	if m.hits != nil {
		m.hits.barRow = 3 // title, album, then the progress line
	}

	return rule + "\n" + lipgloss.JoinHorizontal(lipgloss.Top, art,
		lipgloss.JoinVertical(lipgloss.Left, line1, album, line2, line4)) + "\n"
}

// viewPlayerBarImage is the player bar with the real, pixelated cover. Only
// lines that change with the track sit beside the image; the progress line,
// which changes all the time, goes below it, so the image is drawn again
// only when the track changes rather than on every tick.
func (m Model) viewPlayerBarImage(w int) (string, bool) {
	if !m.imagesOn() || m.track == nil {
		return "", false
	}
	const rows = 4
	cols := max((rows*max(m.caps.CellH, 1)+max(m.caps.CellW, 1)/2)/max(m.caps.CellW, 1), 4)
	img := m.coverImage(cols, rows)
	if img == nil {
		return "", false
	}
	t := m.track
	rule := lipgloss.NewStyle().Foreground(colTrack).Render(strings.Repeat("─", w))

	lines := make([]string, rows)
	blank := strings.Repeat(" ", cols)
	for i := range lines {
		lines[i] = blank
	}
	lines[0] = m.placeImage(img) + blank
	art := strings.Join(lines, "\n")

	infoW := max(w-cols-2, 20)
	info := lipgloss.JoinVertical(lipgloss.Left,
		ansi.Truncate(m.barTitleOnly(t), infoW, "…"),
		ansi.Truncate(m.theme.artist.UnsetBold().Render(strings.Join(t.ArtistNames, ", ")), infoW, "…"),
		ansi.Truncate(m.theme.album.Render(t.AlbumName), infoW, "…"),
		m.modeBadges()+m.theme.dim.Render("   ")+m.volumeBar(min(infoW-24, 30)),
	)
	if m.hits != nil {
		m.hits.barRow = rows + 1
	}
	return rule + "\n" + lipgloss.JoinHorizontal(lipgloss.Top, art, "  ", info) + "\n" +
		m.barProgress(w, 0), true
}

// barTitle is the track name, like and DJ marks, then the artists.
func (m Model) barTitle(t *daemon.ApiTrack) string {
	return m.barTitleOnly(t) + m.theme.dim.Render("  ") +
		m.theme.artist.UnsetBold().Render(strings.Join(t.ArtistNames, ", "))
}

func (m Model) barTitleOnly(t *daemon.ApiTrack) string {
	heart := m.heart(t.Uri, " ")
	dj := ""
	if m.playingDj() {
		dj = m.theme.pill.Render("DJ") + " "
	}
	return dj + m.theme.title.Render(t.Name) + heart
}

// barProgress is the state icon, progress bar and times, w wide, starting
// left cells into the bar.
func (m Model) barProgress(w, left int) string {
	t := m.track
	pos, dur := m.position(), int64(t.Duration)
	times := fmtDuration(pos) + " / " + fmtDuration(dur)
	icon := m.stateIcon()
	barW := max(w-lipgloss.Width(icon)-len(times)-4, 5)
	if m.hits != nil {
		m.hits.progressX = 2 + left + lipgloss.Width(icon) + 2
		m.hits.progressW = barW
	}
	return icon + "  " + m.progressBar(barW, pos, dur) + "  " + m.theme.dim.Render(times)
}

func (m Model) stateIcon() string {
	switch {
	case m.buffering:
		return m.spinner.View()
	case m.stopped:
		return m.theme.accentTxt.Render("■")
	case m.paused:
		return m.theme.accentTxt.Render("‖")
	}
	return m.theme.accentTxt.Render("▶")
}

// --- connecting / auth / errors ---

func (m Model) viewConnecting() string {
	return m.splash("Connecting to Spotify…")
}

func (m Model) viewFatal() string {
	msg := "unknown error"
	if m.fatal != nil {
		msg = m.fatal.Error()
	}
	return m.theme.card.BorderForeground(colError).Render(
		m.theme.errorTxt.Bold(true).Render("The player stopped") + "\n\n" +
			lipgloss.NewStyle().Width(min(60, m.width-12)).Foreground(colSubtle).Render(msg) + "\n\n" +
			m.theme.dim.Render("Details are in spotui.log in your config folder.") + "\n\n" +
			m.spinner.View() + " " + m.theme.text.Render(m.restartLabel()),
	)
}

func (m Model) viewAuth() string {
	if m.auth == nil {
		return m.viewConnecting()
	}

	lines := []string{
		m.theme.title.Render("Link your Spotify account"),
		"",
		m.theme.text.Render("Open this page on any device and approve:"),
		m.theme.link.Render(m.auth.Url),
	}
	if m.auth.Code != "" {
		lines = append(lines, "",
			m.theme.text.Render("If asked, enter the code:"),
			m.theme.code.Render(m.auth.Code))
	}
	if !m.auth.ExpiresAt.IsZero() {
		left := time.Until(m.auth.ExpiresAt).Round(time.Second)
		if left > 0 {
			lines = append(lines, "", m.theme.dim.Render(fmt.Sprintf("Code expires in %s", left)))
		}
	}
	lines = append(lines, "", m.spinner.View()+m.theme.dim.Render(" Waiting for approval…"))

	return m.theme.card.Render(lipgloss.JoinVertical(lipgloss.Left, lines...))
}

// --- now playing ---

func (m Model) viewNowPlaying(w int) string {
	// Room inside the card: header, footer, paddings and borders.
	availH := m.height - 12
	availW := w - 8

	vizH := 0
	if m.vizVisible() && availH >= 14 {
		vizH = clamp(availH/4, 4, 8)
		if m.vizStyle == "piano" {
			vizH = clamp(availH*2/5, 6, 14)
		}
		availH -= vizH + 1
	}

	// Prefer the cover beside the info, shrinking both (cover never below
	// 12 px) rather than dropping the cover on smaller terminals.
	coverSize := 0
	if m.cfg.Cover.Enabled && m.track != nil {
		coverSize = min(m.pixSize, availH*2)
	}
	infoWidth := clamp(availW-4-coverSize, 30, 56)
	info := m.viewTrackInfo(infoWidth)

	var content string
	if coverSize > 0 {
		size := min(coverSize, availW-4-infoWidth)
		size -= size % 2
		if size >= 12 {
			content = lipgloss.JoinHorizontal(lipgloss.Center, m.coverView(size), "    ", info)
		}
	}
	if content == "" {
		content = info
	}
	if vizH > 0 {
		content = lipgloss.JoinVertical(lipgloss.Left, content, "",
			m.viewVisualizer(lipgloss.Width(content), vizH))
	}

	return m.theme.card.Render(content)
}

// coverView returns the cover at size, cached, or a placeholder while it loads.
func (m Model) coverView(size int) string {
	if m.coverImg == nil {
		return m.coverPlaceholder(size)
	}
	if size == m.pixSize && m.coverPix != nil {
		return m.coverPix.Render()
	}
	if m.coverFit != nil {
		if p, ok := m.coverFit[size]; ok {
			return p.Render()
		}
		p := cover.Pixelate(m.coverImg, size, m.levels)
		m.coverFit[size] = p
		return p.Render()
	}
	return m.coverPlaceholder(size)
}

func (m Model) coverPlaceholder(size int) string {
	row := m.theme.dim.Render(strings.Repeat("░", size))
	rows := make([]string, size/2)
	for i := range rows {
		rows[i] = row
	}
	return strings.Join(rows, "\n")
}

func (m Model) viewTrackInfo(w int) string {
	if m.track == nil {
		return m.viewNothingPlaying(w)
	}
	return lipgloss.JoinVertical(lipgloss.Left, m.viewTrackStatic(w, true), "", m.viewTrackDynamic(w))
}

func (m Model) viewNothingPlaying(w int) string {
	tip := func(key, text string) string {
		return m.theme.key.Width(9).Render(key) + m.theme.text.Render(text)
	}
	return lipgloss.JoinVertical(lipgloss.Left,
		m.theme.title.Render("Nothing playing yet"),
		"",
		lipgloss.NewStyle().Width(w).Foreground(colSubtle).Render(
			"This terminal is \""+m.cfg.DeviceName+"\" in Spotify Connect: pick it on your phone, or:"),
		"",
		tip("2", "your library"),
		tip("3", "search"),
		tip("D", "start Spotify's DJ"),
		tip("d", "pull playback here from another device"),
		tip("ctrl+k", "anything else, by name"),
		tip("?", "all keys"),
	)
}

// viewTrackStatic is title, artist and album: what changes only with the
// track. scroll lets a long title move (not beside a Sixel image, where
// every change means drawing the image again).
func (m Model) viewTrackStatic(w int, scroll bool) string {
	t := m.track
	trunc := lipgloss.NewStyle().MaxWidth(w)

	heart := m.heart(t.Uri, "  ")
	name := t.Name
	if scroll {
		name = marquee(t.Name, w-lipgloss.Width(heart), time.Now())
	}
	title := trunc.Render(m.theme.title.Render(name) + heart)
	artist := trunc.Render(m.theme.artist.Render(strings.Join(t.ArtistNames, ", ")))
	album := t.AlbumName
	if len(t.ReleaseDate) >= 4 {
		album += " · " + t.ReleaseDate[:4]
	}
	albumLine := trunc.Render(m.theme.album.Render(album))
	lines := []string{title, artist, albumLine}
	if m.playingDj() {
		lines = append(lines, "", m.theme.pill.Render("DJ"))
	}
	return lipgloss.JoinVertical(lipgloss.Left, lines...)
}

// viewTrackDynamic is everything that moves while a track plays.
func (m Model) viewTrackDynamic(w int) string {
	return m.trackDynamic(w, m.cfg.Lyrics.NowPlayingLine)
}

// trackDynamic is viewTrackDynamic, with the current lyric line or not.
func (m Model) trackDynamic(w int, lyricLine bool) string {
	t := m.track
	pos := m.position()
	dur := int64(t.Duration)

	stateText := "Playing"
	switch {
	case m.buffering:
		stateText = "Loading"
	case m.stopped:
		stateText = "Stopped"
	case m.paused:
		stateText = "Paused"
	}
	state := m.stateIcon() + " " + m.theme.text.Render(stateText)

	posStr, durStr := fmtDuration(pos), fmtDuration(dur)
	times := m.theme.dim.Render(posStr) +
		strings.Repeat(" ", max(w-len(posStr)-len(durStr), 1)) +
		m.theme.dim.Render(durStr)

	modes := m.modeBadges()
	status := state + strings.Repeat(" ", max(w-lipgloss.Width(state)-lipgloss.Width(modes), 1)) + modes

	parts := []string{
		status,
		m.progressBar(w, pos, dur),
		times,
		"",
		m.volumeBar(w),
	}
	if lyricLine && m.lyrics != nil && len(m.lyrics.Synced) > 0 {
		line := m.currentLyric()
		if line == "" {
			line = "♪"
		}
		parts = append(parts, "", m.theme.album.Foreground(m.theme.accent).Render(ansi.Truncate("“"+line+"”", w, "…")))
	}
	return lipgloss.JoinVertical(lipgloss.Left, parts...)
}

func (m Model) modeBadges() string {
	on := m.theme.accentTxt
	off := m.theme.dim

	shuffle := off.Render("⇄ shuffle")
	if m.shuffle {
		shuffle = on.Render("⇄ shuffle")
	}

	repeat := off.Render("↻ repeat")
	switch {
	case m.repeatTrack:
		repeat = on.Render("↻ track")
	case m.repeatCtx:
		repeat = on.Render("↻ all")
	}
	return shuffle + "  " + repeat
}

func (m Model) progressBar(w int, pos, dur int64) string {
	bar := m.drawProgressBar(w, pos, dur)
	if m.hits != nil {
		m.hits.barText = ansi.Strip(bar)
	}
	return bar
}

func (m Model) drawProgressBar(w int, pos, dur int64) string {
	if w < 3 {
		return ""
	}
	ratio := 0.0
	if dur > 0 {
		ratio = float64(pos) / float64(dur)
	}
	filled := clamp(int(ratio*float64(w-1)), 0, w-1)
	if m.progressStyle() != "plain" {
		if played, ok := m.fancyProgress(filled); ok {
			return played + lipgloss.NewStyle().Foreground(colTrack).Render(strings.Repeat("━", w-1-filled))
		}
	}
	return m.theme.accentTxt.Render(strings.Repeat("━", filled)+"●") +
		lipgloss.NewStyle().Foreground(colTrack).Render(strings.Repeat("━", w-1-filled))
}

func (m Model) volumeBar(w int) string {
	pct := 0
	if m.volumeMax > 0 {
		pct = int(m.volume * 100 / m.volumeMax)
	}
	// Plain text instead of speaker emoji: emoji widths differ between
	// terminals (notably on Windows) and would break the alignment.
	icon := m.theme.dim.Render("vol")
	label := fmt.Sprintf("%3d%%", pct)
	barW := max(min(w-lipgloss.Width(icon)-len(label)-2, 24), 4)
	filled := barW * pct / 100
	bar := m.theme.accentTxt.Render(strings.Repeat("■", filled)) +
		lipgloss.NewStyle().Foreground(colTrack).Render(strings.Repeat("■", barW-filled))
	return icon + " " + bar + " " + m.theme.dim.Render(label)
}

func fmtDuration(ms int64) string {
	s := ms / 1000
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}
