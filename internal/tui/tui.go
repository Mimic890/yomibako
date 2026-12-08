// Package tui is the interactive menu: pick a link, pick volumes, watch the download, check for
// new chapters and keep the cookies fresh without remembering any command.
package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/Mimic890/yomibako/internal/app"
	"github.com/Mimic890/yomibako/internal/build"
	"github.com/Mimic890/yomibako/internal/check"
	"github.com/Mimic890/yomibako/internal/pipeline"
	"github.com/Mimic890/yomibako/internal/source"
	"github.com/Mimic890/yomibako/internal/state"
)

// Run starts the menu for a project directory.
func Run(home string) error {
	a, err := app.Open(home)
	if err != nil {
		return err
	}
	program := tea.NewProgram(newModel(a), tea.WithAltScreen())
	_, err = program.Run()
	return err
}

var (
	styleTitle  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("212"))
	styleMuted  = lipgloss.NewStyle().Foreground(lipgloss.Color("244"))
	styleAccent = lipgloss.NewStyle().Foreground(lipgloss.Color("39"))
	styleOK     = lipgloss.NewStyle().Foreground(lipgloss.Color("42"))
	styleWarn   = lipgloss.NewStyle().Foreground(lipgloss.Color("214"))
	styleErr    = lipgloss.NewStyle().Foreground(lipgloss.Color("203"))
	stylePick   = lipgloss.NewStyle().Background(lipgloss.Color("236")).Foreground(lipgloss.Color("255"))
	styleHelp   = lipgloss.NewStyle().Foreground(lipgloss.Color("240"))
	styleBox    = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("240")).Padding(0, 2)
)

type screen int

const (
	screenMenu screen = iota
	screenURL
	screenVolumes
	screenProgress
	screenDone
	screenTitles
	screenCheck
	screenCookies
	screenCookieInput
	screenInfo
	screenAdded
	screenLayout
	screenFormat
	screenSync
	screenPick
)

type menuItem struct {
	title string
	hint  string
}

var menu = []menuItem{
	{"Добавить тайтл", "карточка и запись в state.json, без скачивания"},
	{"Скачать тайтл", "выбрать тома, раскладку и формат"},
	{"Мои тайтлы", "что уже скачано и куда"},
	{"Проверить новые главы", "спросить сайты по записям в state.json"},
	{"Синхронизация", "сайт, state.json и файлы на диске"},
	{"Куки", "любые файлы в cookies/: строка Cookie или экспорт"},
	{"Папка проекта", "где лежат конфиг, state и файлы"},
	{"Выход", ""},
}

// messages
type volumesMsg struct {
	src     source.Source
	title   source.Title
	volumes []build.Volume
	err     error
}
type progressMsg struct {
	label      string
	chapters   int
	total      int
	done       int
	volumes    int
	allVolumes int
}
type volumeMsg struct {
	done, total int
	result      pipeline.Result
}
type downloadMsg struct {
	results []pipeline.Result
	err     error
	dur     time.Duration
}
type checkMsg struct{ reports []check.Report }
type syncMsg struct{ reports []app.SyncTitle }
type addedMsg struct {
	info app.Info
	err  error
}
type cookieSavedMsg struct {
	name  string
	count int
	err   error
}

// Model is the whole UI state.
type Model struct {
	app    *app.App
	home   string
	screen screen
	width  int
	height int
	cursor int

	menuItems []menuItem
	input     textinput.Model
	inputFor  string

	spinner spinner.Model

	src     source.Source
	title   source.Title
	link    string
	volumes []build.Volume
	chosen  map[string]bool
	pick    int

	flow       string
	added      app.Info
	pickTitles []state.Title
	pickCursor int
	layouts    []string
	layoutPick int
	formats    []string
	formatPick int
	layout     string
	format     string

	chapters     int
	allChapters  int
	volumeDone   int
	volumeTotal  int
	currentLabel string

	results []pipeline.Result
	dur     time.Duration
	reports []check.Report
	syncs   []app.SyncTitle
	cookies []app.CookieInfo

	err     error
	busy    bool
	status  string
	channel chan tea.Msg
	cancel  context.CancelFunc
}

func newModel(a *app.App) *Model {
	input := textinput.New()
	input.Placeholder = "https://ranobelib.me/ru/book/..."
	input.CharLimit = 0
	input.Width = 72
	input.Prompt = "> "

	spin := spinner.New()
	spin.Spinner = spinner.Dot
	spin.Style = styleAccent

	return &Model{
		app:       a,
		home:      a.Config.ProjectDir,
		screen:    screenMenu,
		menuItems: menu,
		input:     input,
		spinner:   spin,
		chosen:    map[string]bool{},
	}
}

func (m *Model) Init() tea.Cmd { return nil }

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil
	case tea.KeyMsg:
		return m.handleKey(msg)
	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd
	case volumesMsg:
		m.busy = false
		m.status = ""
		if msg.err != nil {
			m.err = msg.err
			return m, nil
		}
		m.src, m.title, m.volumes = msg.src, msg.title, msg.volumes
		m.chosen = map[string]bool{}
		m.pick = 0
		m.screen = screenVolumes
		return m, nil
	case addedMsg:
		m.busy = false
		m.status = ""
		if msg.err != nil {
			m.err = msg.err
			return m, nil
		}
		m.added = msg.info
		m.screen = screenAdded
		return m, nil
	case progressMsg:
		m.currentLabel = msg.label
		m.chapters = msg.chapters
		m.allChapters = msg.total
		m.volumeDone = msg.done
		m.volumeTotal = msg.allVolumes
		return m, m.wait()
	case volumeMsg:
		m.volumeDone = msg.done
		m.volumeTotal = msg.total
		m.results = append(m.results, msg.result)
		return m, m.wait()
	case downloadMsg:
		m.busy = false
		m.results = msg.results
		m.dur = msg.dur
		m.err = msg.err
		m.screen = screenDone
		return m, nil
	case checkMsg:
		m.busy = false
		m.reports = msg.reports
		m.screen = screenCheck
		return m, nil
	case syncMsg:
		m.busy = false
		m.syncs = msg.reports
		m.screen = screenSync
		return m, nil
	case cookieSavedMsg:
		m.busy = false
		if msg.err != nil {
			m.err = msg.err
			m.status = ""
			return m, nil
		}
		m.cookies = m.app.Cookies()
		m.screen = screenCookies
		m.status = fmt.Sprintf("куки %s сохранены: %d штук", m.app.Registry.Label(msg.name), msg.count)
		return m, nil
	}
	return m, nil
}

func (m *Model) handleKey(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	if key.String() == "ctrl+c" {
		if m.cancel != nil {
			m.cancel()
		}
		return m, tea.Quit
	}

	switch m.screen {
	case screenMenu:
		return m.keyMenu(key)
	case screenURL:
		return m.keyInput(key, "url")
	case screenCookieInput:
		return m.keyInput(key, "cookie")
	case screenVolumes:
		return m.keyVolumes(key)
	case screenLayout:
		return m.keyLayout(key)
	case screenFormat:
		return m.keyFormat(key)
	case screenSync:
		return m.keySync(key)
	case screenPick:
		return m.keyPick(key)
	case screenProgress:
		if key.String() == "esc" && m.cancel != nil {
			m.cancel()
			m.status = "останавливаю после текущей главы"
		}
		return m, nil
	case screenDone, screenTitles, screenCheck, screenInfo, screenAdded:
		if key.String() == "esc" || key.String() == "q" || key.String() == "enter" {
			m.err = nil
			m.screen = screenMenu
			m.status = ""
		}
		return m, nil
	case screenCookies:
		return m.keyCookies(key)
	}
	return m, nil
}

func (m *Model) keyMenu(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch key.String() {
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
		}
	case "down", "j":
		if m.cursor < len(m.menuItems)-1 {
			m.cursor++
		}
	case "q":
		return m, tea.Quit
	case "enter", " ":
		return m.choose(m.cursor)
	}
	return m, nil
}

func (m *Model) choose(index int) (tea.Model, tea.Cmd) {
	m.err = nil
	m.status = ""
	switch index {
	case 0:
		m.flow = "add"
		m.input.SetValue("")
		m.input.Placeholder = "https://ranobelib.me/ru/book/..."
		m.input.Focus()
		m.screen = screenURL
		return m, textinput.Blink
	case 1:
		if len(m.app.State.Titles) == 0 {
			m.status = "сначала добавь тайтл: «Добавить тайтл» или yomibako add <ссылка>"
			return m, nil
		}
		m.flow = "get"
		m.pickTitles = m.app.State.Titles
		m.pickCursor = 0
		m.screen = screenPick
		return m, nil
	case 2:
		m.screen = screenTitles
		return m, nil
	case 3:
		m.busy = true
		m.screen = screenCheck
		return m, m.startCheck()
	case 4:
		m.busy = true
		m.screen = screenSync
		return m, m.startSync()
	case 5:
		m.cookies = m.app.Cookies()
		m.screen = screenCookies
		m.cursor = 0
		return m, nil
	case 6:
		m.screen = screenInfo
		return m, nil
	default:
		return m, tea.Quit
	}
}

func (m *Model) keyInput(key tea.KeyMsg, purpose string) (tea.Model, tea.Cmd) {
	switch key.String() {
	case "esc":
		m.input.Blur()
		m.screen = screenMenu
		if purpose == "cookie" {
			m.screen = screenCookies
		}
		return m, nil
	case "enter":
		value := strings.TrimSpace(m.input.Value())
		if value == "" {
			return m, nil
		}
		m.input.Blur()
		if purpose == "url" {
			m.link = value
			m.busy = true
			m.status = "читаю тайтл..."
			if m.flow == "add" {
				return m, m.addTitle(value)
			}
			return m, m.loadVolumes(value)
		}
		m.busy = true
		m.status = "сохраняю куки..."
		name := m.inputFor
		return m, m.saveCookie(name, []byte(value))
	}

	var cmd tea.Cmd
	m.input, cmd = m.input.Update(key)
	return m, cmd
}

func (m *Model) keyVolumes(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	total := len(m.volumes)
	switch key.String() {
	case "esc":
		m.screen = screenMenu
		return m, nil
	case "up", "k":
		if m.pick > 0 {
			m.pick--
		}
	case "down", "j":
		if m.pick < total-1 {
			m.pick++
		}
	case " ":
		if total > 0 {
			label := m.volumes[m.pick].Label
			m.chosen[label] = !m.chosen[label]
		}
	case "a":
		if len(m.chosen) == total {
			m.chosen = map[string]bool{}
			return m, nil
		}
		all := make(map[string]bool, total)
		for _, volume := range m.volumes {
			all[volume.Label] = true
		}
		m.chosen = all
	case "n":
		// Everything that is not recorded yet.
		recorded := m.app.State.Find(m.src.Name(), m.title.Slug)
		m.chosen = map[string]bool{}
		for _, volume := range m.volumes {
			known := false
			if recorded != nil {
				_, known = recorded.Volume(volume.Label)
			}
			if !known {
				m.chosen[volume.Label] = true
			}
		}
	case "enter":
		selected := make([]string, 0, len(m.chosen))
		for _, volume := range m.volumes {
			if m.chosen[volume.Label] {
				selected = append(selected, volume.Label)
			}
		}
		if len(selected) == 0 {
			m.status = "ничего не выбрано: пробел отмечает том, a - все"
			return m, nil
		}
		m.layouts = app.LayoutsFor(m.src.Kind())
		m.layoutPick = 0
		m.screen = screenLayout
		m.status = fmt.Sprintf("выбрано томов: %d", len(selected))
		return m, nil
	}
	return m, nil
}

// keyLayout picks how the title is split into files.
func (m *Model) keyLayout(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch key.String() {
	case "esc":
		m.screen = screenVolumes
		m.status = ""
	case "up", "k":
		if m.layoutPick > 0 {
			m.layoutPick--
		}
	case "down", "j":
		if m.layoutPick < len(m.layouts)-1 {
			m.layoutPick++
		}
	case "enter":
		m.layout = m.layouts[m.layoutPick]
		m.formats = build.Formats(m.src.Kind())
		m.formatPick = 0
		m.screen = screenFormat
		m.status = ""
	}
	return m, nil
}

// keyFormat picks the file format and starts the download.
func (m *Model) keyFormat(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch key.String() {
	case "esc":
		m.screen = screenLayout
	case "up", "k":
		if m.formatPick > 0 {
			m.formatPick--
		}
	case "down", "j":
		if m.formatPick < len(m.formats)-1 {
			m.formatPick++
		}
	case "enter":
		m.format = m.formats[m.formatPick]
		selected := make([]string, 0, len(m.chosen))
		for _, volume := range m.volumes {
			if m.chosen[volume.Label] {
				selected = append(selected, volume.Label)
			}
		}
		m.busy = true
		m.results = nil
		m.status = ""
		m.volumeDone, m.volumeTotal = 0, len(selected)
		m.screen = screenProgress
		return m, m.startDownload(selected, m.layout, m.format)
	}
	return m, nil
}

// keyPick chooses a tracked title to download.
func (m *Model) keyPick(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch key.String() {
	case "esc", "q":
		m.screen = screenMenu
	case "up", "k":
		if m.pickCursor > 0 {
			m.pickCursor--
		}
	case "down", "j":
		if m.pickCursor < len(m.pickTitles)-1 {
			m.pickCursor++
		}
	case "enter":
		if len(m.pickTitles) == 0 {
			return m, nil
		}
		m.link = m.pickTitles[m.pickCursor].Name
		m.busy = true
		m.status = "читаю тома с сайта..."
		return m, m.loadVolumes(m.link)
	}
	return m, nil
}

// keySync handles the sync screen: f fixes what it found, esc goes back.
func (m *Model) keySync(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch key.String() {
	case "esc", "q", "enter":
		m.screen = screenMenu
		m.status = ""
	case "f":
		fixed := 0
		for i := range m.syncs {
			if m.syncs[i].HasWork() {
				m.app.Apply(m.syncs[i])
				fixed++
			}
		}
		if fixed > 0 {
			m.status = fmt.Sprintf("починил тайтлов: %d", fixed)
			m.busy = true
			return m, m.startSync()
		}
		m.status = "чинить нечего"
	}
	return m, nil
}

func (m *Model) keyCookies(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch key.String() {
	case "esc", "q":
		m.screen = screenMenu
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
		}
	case "down", "j":
		if m.cursor < len(m.cookies)-1 {
			m.cursor++
		}
	case "d":
		if len(m.cookies) > 0 {
			name := m.cookies[m.cursor].Name
			if err := m.app.ClearCookie(name); err != nil {
				m.err = err
				break
			}
			m.cookies = m.app.Cookies()
			m.status = "куки " + m.app.Registry.Label(name) + " удалены"
			for _, info := range m.cookies {
				if info.Name == name && info.Cookies > 0 {
					m.status = "файл источника удалён, но куки " + info.Label + " ещё берутся из других файлов папки"
				}
			}
		}
	case "enter":
		if len(m.cookies) > 0 {
			name := m.cookies[m.cursor].Name
			m.inputFor = name
			m.input.SetValue("")
			m.input.Placeholder = "вставь строку Cookie: ***; ..."
			m.input.Focus()
			m.screen = screenCookieInput
			return m, textinput.Blink
		}
	}
	return m, nil
}

// ── commands ────────────────────────────────────────────────────────────────────────────────────

func (m *Model) wait() tea.Cmd {
	channel := m.channel
	return func() tea.Msg {
		if channel == nil {
			return nil
		}
		return <-channel
	}
}

func (m *Model) loadVolumes(link string) tea.Cmd {
	a := m.app
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		src, title, volumes, err := a.PlanFor(ctx, link)
		return volumesMsg{src: src, title: title, volumes: volumes, err: err}
	}
}

// addTitle records the title card in state.json without downloading anything.
func (m *Model) addTitle(link string) tea.Cmd {
	a := m.app
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		info, err := a.Add(ctx, link)
		return addedMsg{info: info, err: err}
	}
}

// startDownload builds the selected volumes with the layout and the format the user picked.
func (m *Model) startDownload(labels []string, layout, format string) tea.Cmd {
	a := m.app
	link := m.link

	channel := make(chan tea.Msg, 512)
	m.channel = channel
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel

	opts := app.DownloadOptions{
		Link:    link,
		Volumes: labels,
		Layout:  layout,
		Format:  format,
		Progress: func(format_ string, args ...any) {
			line := fmt.Sprintf(format_, args...)
			select {
			case channel <- progressMsg{label: line}:
			default:
			}
		},
		OnChapter: func(done, total int) {
			select {
			case channel <- progressMsg{chapters: done, total: total}:
			default:
			}
		},
		OnVolume: func(done, total int, result pipeline.Result) {
			select {
			case channel <- volumeMsg{done: done, total: total, result: result}:
			default:
			}
		},
	}

	go func() {
		started := time.Now()
		results, err := a.Download(ctx, opts)
		cancel()
		channel <- downloadMsg{results: results, err: err, dur: time.Since(started)}
	}()
	return m.wait()
}

func (m *Model) startCheck() tea.Cmd {
	a := m.app
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		reports := a.Reports(ctx)
		for i := range reports {
			if reports[i].Err == nil {
				if recorded := a.State.Find(reports[i].Title.Source, reports[i].Title.Slug); recorded != nil {
					recorded.CheckedAt = time.Now().UTC().Format(time.RFC3339)
				}
			}
		}
		_ = a.Save()
		return checkMsg{reports: reports}
	}
}

// startSync compares the site, the state file and the disk for every title.
func (m *Model) startSync() tea.Cmd {
	a := m.app
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		return syncMsg{reports: a.Sync(ctx)}
	}
}

func (m *Model) saveCookie(name string, body []byte) tea.Cmd {
	a := m.app
	return func() tea.Msg {
		count, err := a.SetCookie(name, body)
		return cookieSavedMsg{name: name, count: count, err: err}
	}
}

// ── view ───────────────────────────────────────────────────────────────────────────────────────

func (m *Model) View() string {
	var body string
	switch m.screen {
	case screenMenu:
		body = m.viewMenu()
	case screenURL:
		body = m.viewURL()
	case screenVolumes:
		body = m.viewVolumes()
	case screenProgress:
		body = m.viewProgress()
	case screenDone:
		body = m.viewDone()
	case screenTitles:
		body = m.viewTitles()
	case screenCheck:
		body = m.viewCheck()
	case screenCookies:
		body = m.viewCookies()
	case screenCookieInput:
		body = m.viewCookieInput()
	case screenInfo:
		body = m.viewInfo()
	case screenAdded:
		body = m.viewAdded()
	case screenLayout:
		body = m.viewLayout()
	case screenFormat:
		body = m.viewFormat()
	case screenSync:
		body = m.viewSync()
	case screenPick:
		body = m.viewPick()
	}

	if m.err != nil {
		body += "\n" + styleErr.Render("ошибка: "+m.err.Error())
	}
	if m.status != "" {
		body += "\n" + styleMuted.Render(m.status)
	}
	return lipgloss.NewStyle().Padding(1, 2).Render(m.header() + "\n\n" + body)
}

func (m *Model) header() string {
	left := styleTitle.Render("yomibako")
	right := styleHelp.Render(m.home)
	return lipgloss.JoinHorizontal(lipgloss.Center, left, "  ", right)
}

func (m *Model) viewMenu() string {
	lines := make([]string, 0, len(m.menuItems))
	for i, item := range m.menuItems {
		cursor := "  "
		title := item.title
		hint := styleHelp.Render(item.hint)
		if i == m.cursor {
			cursor = styleAccent.Render("▸ ")
			title = stylePick.Render(" " + item.title + " ")
		}
		lines = append(lines, cursor+title+"  "+hint)
	}
	stats := fmt.Sprintf("тайтлов: %d · томов: %d", len(m.app.State.Titles), totalVolumes(m.app))
	footer := styleHelp.Render("↑↓ выбор · enter открыть · q выход")
	return strings.Join(lines, "\n") + "\n\n" + styleMuted.Render(stats) + "\n" + footer
}

func (m *Model) viewURL() string {
	return styleAccent.Render("ссылка на тайтл") + "\n\n" + m.input.View() +
		"\n\n" + styleHelp.Render("enter прочитать · esc назад")
}

func (m *Model) viewVolumes() string {
	var out strings.Builder
	out.WriteString(styleAccent.Render(m.title.Title) + "  " + styleMuted.Render(m.app.Registry.Label(m.src.Name())) + "\n")
	out.WriteString(styleMuted.Render(fmt.Sprintf("томов: %d, глав: %d", len(m.volumes), countChapters(m.volumes))) + "\n\n")

	recorded := m.app.State.Find(m.src.Name(), m.title.Slug)
	visible := m.height - 12
	if visible < 5 {
		visible = 20
	}
	start := 0
	if m.pick >= visible {
		start = m.pick - visible + 1
	}
	for i := start; i < len(m.volumes) && i < start+visible; i++ {
		volume := m.volumes[i]
		mark := "[ ]"
		if m.chosen[volume.Label] {
			mark = styleOK.Render("[x]")
		}
		line := fmt.Sprintf("%s %s %4d глав", mark, pad(build.VolumeTitle(volume.Label), 10), len(volume.Chapters))
		if recorded != nil {
			if known, ok := recorded.Volume(volume.Label); ok {
				line += styleOK.Render(fmt.Sprintf("  скачан (%d)", known.Chapters))
			}
		}
		if i == m.pick {
			line = stylePick.Render(" " + line + " ")
		}
		out.WriteString(line + "\n")
	}
	out.WriteString("\n" + styleHelp.Render("пробел отметить · a все · n только новое · enter скачать · esc назад"))
	return out.String()
}

func (m *Model) viewProgress() string {
	bar := progressBar(m.chapters, m.allChapters, 40)
	out := styleAccent.Render("скачиваю") + "\n\n"
	out += fmt.Sprintf("том %d из %d\n", max(m.volumeDone, 1), max(m.volumeTotal, 1))
	out += bar + fmt.Sprintf("  %d/%d глав\n\n", m.chapters, m.allChapters)
	if m.currentLabel != "" {
		out += styleMuted.Render(m.currentLabel)
	}
	out += "\n\n" + styleHelp.Render("esc остановить")
	return out
}

func (m *Model) viewDone() string {
	var out strings.Builder
	if m.err != nil {
		out.WriteString(styleErr.Render("не получилось: "+m.err.Error()) + "\n\n")
	}
	if len(m.results) > 0 {
		out.WriteString(styleOK.Render("готово") + styleMuted.Render(fmt.Sprintf(" · %d файлов · %s", len(m.results), m.dur.Round(time.Second))) + "\n\n")
		limit := len(m.results)
		if limit > 12 {
			limit = 12
		}
		for _, result := range m.results[:limit] {
			out.WriteString(fmt.Sprintf("  %s %4d глав  %8s\n", pad(build.VolumeTitle(result.Label), 12), result.Chapters, pipeline.HumanSize(result.Size)))
		}
		if len(m.results) > limit {
			out.WriteString(styleMuted.Render(fmt.Sprintf("  … и ещё %d", len(m.results)-limit)) + "\n")
		}
		out.WriteString("\n" + styleMuted.Render(m.app.Config.OutPath()) + "\n")
	}
	out.WriteString("\n" + styleHelp.Render("enter в меню"))
	return out.String()
}

func (m *Model) viewTitles() string {
	stats := fmt.Sprintf("папка: %s\nstate: %s\n\n", m.app.Config.OutPath(), m.app.Config.StatePath())
	if len(m.app.State.Titles) == 0 {
		return stats + styleMuted.Render("пока ничего не скачано") + "\n\n" + styleHelp.Render("esc в меню")
	}
	var out strings.Builder
	out.WriteString(stats)
	out.WriteString(styleMuted.Render(pad("ТАЙТЛ", 38)+pad("ИСТОЧНИК", 14)+pad("ТОМОВ", 7)+"ГЛАВ") + "\n")
	for _, title := range m.app.State.Titles {
		chapters := 0
		for _, volume := range title.Volumes {
			chapters += volume.Chapters
		}
		name := title.Name
		if len([]rune(name)) > 36 {
			name = string([]rune(name)[:35]) + "…"
		}
		out.WriteString(pad(name, 38) + pad(m.app.Registry.Label(title.Source), 14) + pad(fmt.Sprintf("%d", len(title.Volumes)), 7) + fmt.Sprintf("%d", chapters) + "\n")
	}
	out.WriteString("\n" + styleHelp.Render("esc в меню · yomibako list показывает пути"))
	return out.String()
}

func (m *Model) viewCheck() string {
	if m.busy {
		return m.spinner.View() + " спрашиваю сайты по записям в state.json..."
	}
	if len(m.reports) == 0 {
		return styleMuted.Render("проверять нечего: сначала что-нибудь скачай") + "\n\n" + styleHelp.Render("esc в меню")
	}
	var out strings.Builder
	news := 0
	for _, report := range m.reports {
		name := report.Title.Name
		if len([]rune(name)) > 44 {
			name = string([]rune(name)[:43]) + "…"
		}
		if report.HasNews() {
			news++
			out.WriteString(styleOK.Render("● ") + name + "\n  " + styleMuted.Render(report.Summary()) + "\n")
			continue
		}
		out.WriteString(styleMuted.Render("· "+name+" - "+report.Summary()) + "\n")
	}
	out.WriteString("\n" + styleMuted.Render(fmt.Sprintf("проверено: %d, с новым: %d", len(m.reports), news)))
	out.WriteString("\n" + styleHelp.Render("esc в меню · скачать новый том: add --all"))
	return out.String()
}

func (m *Model) viewAdded() string {
	info := m.added
	var out strings.Builder
	out.WriteString(styleAccent.Render(info.Title.Title) + "\n")
	if len(info.Title.Authors) > 0 {
		out.WriteString(styleMuted.Render("автор: "+strings.Join(info.Title.Authors, ", ")) + "\n")
	}
	line := m.app.Registry.Label(info.SourceName) + " · " + string(info.Kind)
	if info.Title.Status != "" {
		line += " · " + info.Title.Status
	}
	out.WriteString(styleMuted.Render(line) + "\n\n")

	chapters := 0
	for _, volume := range info.Volumes {
		chapters += len(volume.Chapters)
	}
	out.WriteString(fmt.Sprintf("томов: %d, глав: %d\n\n", len(info.Volumes), chapters))
	for i, volume := range info.Volumes {
		if i == 8 {
			out.WriteString(styleMuted.Render(fmt.Sprintf("… и ещё %d томов", len(info.Volumes)-i)) + "\n")
			break
		}
		out.WriteString(fmt.Sprintf("  %s %d глав\n", pad(build.VolumeTitle(volume.Label), 10), len(volume.Chapters)))
	}
	if info.Known > 0 {
		out.WriteString("\n" + styleMuted.Render(fmt.Sprintf("в state.json уже записано файлов: %d", info.Known)))
	}
	out.WriteString("\n\n" + styleOK.Render("записано в state.json") + "\n")
	out.WriteString(styleHelp.Render("скачать: меню «Скачать тайтл» или yomibako get <имя>") + "\n")
	out.WriteString(styleHelp.Render("enter в меню"))
	return out.String()
}

func (m *Model) viewLayout() string {
	var out strings.Builder
	out.WriteString(styleAccent.Render(m.title.Title) + "\n\n")
	out.WriteString("как сохранять?\n\n")
	for i, layout := range m.layouts {
		line := "  " + build.LayoutTitle(layout)
		if i == m.layoutPick {
			line = stylePick.Render(" " + build.LayoutTitle(layout) + " ")
			line = styleAccent.Render("▸ ") + line
		}
		out.WriteString(line + "\n")
	}
	out.WriteString("\n" + styleHelp.Render("enter дальше · esc к томам"))
	return out.String()
}

func (m *Model) viewFormat() string {
	var out strings.Builder
	out.WriteString(styleAccent.Render(m.title.Title) + styleMuted.Render(" · "+build.LayoutTitle(m.layout)) + "\n\n")
	out.WriteString("в каком формате?\n\n")
	for i, format := range m.formats {
		line := "  " + build.FormatTitle(format)
		if i == m.formatPick {
			line = styleAccent.Render("▸ ") + stylePick.Render(" "+build.FormatTitle(format)+" ")
		}
		out.WriteString(line + "\n")
	}
	out.WriteString("\n" + styleHelp.Render("enter скачать · esc к раскладке"))
	return out.String()
}

func (m *Model) viewPick() string {
	var out strings.Builder
	out.WriteString(styleAccent.Render("что скачать?") + "\n\n")
	visible := m.height - 12
	if visible < 5 {
		visible = 20
	}
	start := 0
	if m.pickCursor >= visible {
		start = m.pickCursor - visible + 1
	}
	for i := start; i < len(m.pickTitles) && i < start+visible; i++ {
		title := m.pickTitles[i]
		line := pad(title.Name, 42) + " " + styleMuted.Render(m.app.Registry.Label(title.Source))
		if count := len(title.Volumes); count > 0 {
			line += styleMuted.Render(fmt.Sprintf("  в базе: %d", count))
		} else {
			line += styleMuted.Render("  ещё не качался")
		}
		if i == m.pickCursor {
			line = stylePick.Render(" " + line + " ")
		}
		out.WriteString(line + "\n")
	}
	out.WriteString("\n" + styleHelp.Render("enter выбрать · esc в меню"))
	return out.String()
}

func (m *Model) viewSync() string {
	if m.busy {
		return m.spinner.View() + " сверяю сайт, state.json и файлы на диске..."
	}
	if len(m.syncs) == 0 {
		return styleMuted.Render("сверять нечего: сначала добавь тайтл") + "\n\n" + styleHelp.Render("esc в меню")
	}
	var out strings.Builder
	broken := 0
	for _, report := range m.syncs {
		name := report.Title.Name
		if len([]rune(name)) > 40 {
			name = string([]rune(name)[:39]) + "…"
		}
		if report.Clean() {
			out.WriteString(styleOK.Render("✓ ") + name + "\n")
			continue
		}
		broken++
		out.WriteString(styleWarn.Render("! ") + name + "\n")
		if report.Err != nil {
			out.WriteString(styleMuted.Render("   сайт недоступен: "+report.Err.Error()) + "\n")
		}
		line := fmt.Sprintf("   сайт: %d томов · база: %d файлов · диск: %d из %d",
			len(report.Site), report.Recorded, report.OnDisk, report.Recorded)
		out.WriteString(styleMuted.Render(line) + "\n")
		if len(report.Missing) > 0 {
			out.WriteString(styleMuted.Render(fmt.Sprintf("   локально нет: %d файлов (база считает скачанными)", len(report.Missing))) + "\n")
		}
		if len(report.Adoptable) > 0 {
			out.WriteString(styleMuted.Render(fmt.Sprintf("   на диске, но не в базе: %d файлов", len(report.Adoptable))) + "\n")
		}
		if len(report.New) > 0 {
			out.WriteString(styleMuted.Render(fmt.Sprintf("   новых томов на сайте: %d", len(report.New))) + "\n")
		}
		if len(report.Grown) > 0 {
			out.WriteString(styleMuted.Render(fmt.Sprintf("   выросших томов: %d", len(report.Grown))) + "\n")
		}
	}
	out.WriteString("\n" + styleMuted.Render(fmt.Sprintf("тайтлов: %d, расходятся: %d", len(m.syncs), broken)))
	out.WriteString("\n" + styleHelp.Render("f починить · esc в меню"))
	return out.String()
}

func (m *Model) viewInfo() string {
	rows := [][2]string{
		{"папка проекта", m.app.Config.ProjectDir},
		{"конфиг", m.app.Config.ConfigPath()},
		{"state.json", m.app.Config.StatePath()},
		{"куки", m.app.Config.CookiesPath()},
		{"книги", m.app.Config.OutPath()},
	}
	var out strings.Builder
	out.WriteString(styleAccent.Render("папка проекта") + "\n\n")
	for _, row := range rows {
		out.WriteString(styleMuted.Render(pad(row[0], 14)) + " " + row[1] + "\n")
	}
	out.WriteString("\n" + styleHelp.Render("state.json правится руками: том считается скачанным по записи в нём"))
	out.WriteString("\n" + styleHelp.Render("esc в меню"))
	return out.String()
}

func (m *Model) viewCookies() string {
	var out strings.Builder
	out.WriteString(styleAccent.Render("куки по источникам") + "\n\n")
	for i, info := range m.cookies {
		line := pad(info.Label, 10) + pad(info.Host, 18) + " "
		if info.Cookies > 0 {
			line += styleOK.Render(fmt.Sprintf("%d шт", info.Cookies))
		} else {
			line += styleWarn.Render("нет")
		}
		if i == m.cursor {
			line = stylePick.Render(" " + line + " ")
		}
		out.WriteString(line + "\n")
	}
	out.WriteString("\n" + styleMuted.Render("файлы: "+m.app.Config.CookiesPath()))
	out.WriteString("\n" + styleHelp.Render("enter вставить строку Cookie · d удалить · esc в меню"))
	return out.String()
}

func (m *Model) viewCookieInput() string {
	title := fmt.Sprintf("куки для %s (%s)", m.app.Registry.Label(m.inputFor), m.app.Registry.Host(m.inputFor))
	return styleAccent.Render(title) + "\n\n" + m.input.View() +
		"\n\n" + styleMuted.Render("строка из DevTools: скопируй значение заголовка Cookie или сам заголовок") +
		"\n" + styleMuted.Render("можно вставить и cookies.txt из экспорта браузера") +
		"\n\n" + styleHelp.Render("enter сохранить · esc отмена")
}

// ── helpers ───────────────────────────────────────────────────────────────────────────────────

// pad keeps columns straight: %-38s in fmt counts bytes, and Cyrillic takes two bytes a letter.
func pad(value string, width int) string {
	if size := lipgloss.Width(value); size < width {
		return value + strings.Repeat(" ", width-size)
	}
	return value
}

func totalVolumes(a *app.App) int {
	total := 0
	for _, title := range a.State.Titles {
		total += len(title.Volumes)
	}
	return total
}

func countChapters(volumes []build.Volume) int {
	total := 0
	for _, volume := range volumes {
		total += len(volume.Chapters)
	}
	return total
}

func progressBar(done, total, width int) string {
	if total <= 0 {
		return styleMuted.Render(strings.Repeat("░", width))
	}
	filled := done * width / total
	if filled > width {
		filled = width
	}
	return styleOK.Render(strings.Repeat("█", filled)) + styleMuted.Render(strings.Repeat("░", width-filled))
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
