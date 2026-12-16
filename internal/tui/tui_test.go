package tui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/Mimic890/yomibako/internal/app"
	"github.com/Mimic890/yomibako/internal/build"
	"github.com/Mimic890/yomibako/internal/check"
	"github.com/Mimic890/yomibako/internal/pipeline"
	"github.com/Mimic890/yomibako/internal/source"
	"github.com/Mimic890/yomibako/internal/state"
)

func testModel(t *testing.T) *Model {
	t.Helper()
	dir := t.TempDir()
	if _, err := app.Init(dir); err != nil {
		t.Fatalf("init: %v", err)
	}
	a, err := app.Open(dir)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	model := newModel(a, &logSink{})
	model.home = dir
	model.title.Title = "Начало после конца"
	model.title.Slug = "14841--beginning-after-the-end-novel"
	if src, ok := a.Registry.ByName("ranobelib"); ok {
		model.src = src
	}
	return model
}

func volumesFixture() []build.Volume {
	out := make([]build.Volume, 0, 3)
	for _, label := range []string{"1", "2", "3"} {
		chapters := make([]source.Chapter, 0, 4)
		for i := 0; i < 4; i++ {
			chapters = append(chapters, source.Chapter{Index: float64(i + 1), DisplayTitle: "Глава"})
		}
		out = append(out, build.Volume{Label: label, Number: len(label), Chapters: chapters})
	}
	return out
}

// Every frame must fit the terminal it is drawn into: a line wider than the screen wraps and the
// boxes fall apart.
func TestScreensFitTheTerminal(t *testing.T) {
	model := testModel(t)
	model.volumes = volumesFixture()
	model.chosen = map[string]bool{"1": true}
	model.layouts = []string{build.LayoutVolumes}
	model.formats = []string{build.FormatEPUB}
	model.unitIndex, model.totalUnits = 2, 3
	model.chapters, model.allChapters = 3, 4
	model.chaptersDone, model.totalChaps = 4, 12
	model.unitLabel = "Том 2"
	model.layout = build.LayoutVolumes
	model.format = build.FormatEPUB
	model.startedAt = time.Now().Add(-time.Minute)
	model.logLines = []string{"12:00:00 старт: 3 файлов, 12 глав", "12:00:01 [INFO] Том 2: сборка, глав 4"}
	model.pickTitles = model.app.State.Titles
	model.deleteTarget = state.Title{Name: "Начало после конца", Source: "ranobelib", Slug: "14841--beginning-after-the-end-novel"}
	model.updates = []string{app.UpdateAppend, app.UpdateRebuild}
	model.reports = []check.Report{
		{Title: state.Title{Name: "С новым"}, New: volumesFixture()[0:1]},
		{Title: state.Title{Name: "Без нового"}},
		{Title: state.Title{Name: "Закончен"}, Skipped: "завершён"},
		{Title: state.Title{Name: "С ошибкой"}, Err: errors.New("сайт недоступен")},
	}

	screens := []screen{
		screenMenu, screenVolumes, screenProgress, screenDone, screenTitles,
		screenCheck, screenCookies, screenInfo, screenAdded, screenLayout,
		screenFormat, screenSync, screenPick, screenURL, screenUpdate, screenDelete,
	}
	for _, size := range [][2]int{{40, 12}, {80, 24}, {100, 32}, {160, 48}} {
		model.width, model.height = size[0], size[1]
		for _, at := range screens {
			model.screen = at
			frame := model.View()
			for _, line := range strings.Split(frame, "\n") {
				if width := ansi.StringWidth(line); width > size[0]-1 {
					t.Fatalf("%dx%d screen %d: line is %d wide: %q", size[0], size[1], at, width, line)
				}
			}
		}
	}
}

// The volume counter must survive chapter updates: it used to be reset to zero by every chapter
// message, so the screen said "том 1 из 1" while the second volume was being built.
func TestChapterMessageKeepsTheVolumeCounter(t *testing.T) {
	model := testModel(t)
	model.screen = screenProgress
	model.unitIndex, model.totalUnits, model.unitLabel = 2, 5, "Том 2"

	model.Update(unitMsg{index: 2, total: 5, label: "Том 2", chapters: 26})
	model.Update(chapterMsg{done: 7, total: 26})

	if model.totalUnits != 5 || model.unitIndex != 2 {
		t.Fatalf("volume counter is %d of %d, want 2 of 5", model.unitIndex, model.totalUnits)
	}
	if model.unitLabel != "Том 2" {
		t.Fatalf("volume name is %q, want Том 2", model.unitLabel)
	}
	model.width, model.height = 100, 32
	if frame := model.View(); !strings.Contains(frame, "том 2 из 5") {
		t.Fatalf("the screen does not show the volume it is building:\n%s", frame)
	}
}

// Speed and the estimate come from what was actually built, not from a guess.
func TestProgressShowsSpeedAndEstimate(t *testing.T) {
	model := testModel(t)
	model.screen = screenProgress
	model.layout = build.LayoutVolumes
	model.unitIndex, model.totalUnits = 1, 2
	model.unitLabel = "Том 1"
	model.chapters, model.allChapters = 10, 20
	model.chaptersDone, model.totalChaps = 30, 50
	model.startedAt = time.Now().Add(-2 * time.Minute)
	model.bytes = 512 << 10
	model.width, model.height = 100, 32

	frame := model.View()
	if !strings.Contains(frame, "глав/мин") {
		t.Fatalf("no speed in the frame:\n%s", frame)
	}
	if !strings.Contains(frame, "КБ/с") {
		t.Fatalf("no download rate in the frame:\n%s", frame)
	}
	if !strings.Contains(frame, "осталось") {
		t.Fatalf("no estimate in the frame:\n%s", frame)
	}
	if !strings.Contains(frame, "лог") {
		t.Fatalf("no log pane in the frame:\n%s", frame)
	}
}

// The pending set is what the download builds: volumes the state already has are not counted, or
// the screen promises files it will never write.
func TestPendingSkipsRecordedVolumes(t *testing.T) {
	model := testModel(t)
	model.volumes = volumesFixture()
	model.chosen = map[string]bool{"1": true, "2": true}

	labels, chapters := model.pending()
	if len(labels) != 2 || chapters != 8 {
		t.Fatalf("pending is %v with %d chapters, want both volumes and 8 chapters", labels, chapters)
	}

	entry := model.app.State.Upsert(state.Title{
		Source: model.src.Name(),
		Slug:   model.title.Slug,
		Name:   model.title.Title,
		Kind:   string(model.src.Kind()),
	})
	entry.SetVolume(state.Volume{Label: "1", Chapters: 4, File: "Том 01.epub"})
	// A record alone is not "built": the file has to be on the disk as well.
	if labels, _ := model.pending(); len(labels) != 2 {
		t.Fatalf("pending is %v without the file, want both volumes", labels)
	}
	dir := filepath.Join(model.app.Config.OutPath(), pipeline.SafeName(model.title.Title))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Том 01.epub"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	labels, chapters = model.pending()
	if len(labels) != 1 || labels[0] != "2" || chapters != 4 {
		t.Fatalf("pending is %v with %d chapters, want only volume 2 with 4 chapters", labels, chapters)
	}
}

// The red block over the menu used to be one cut-off line: at forty columns the half saying what to
// do was an ellipsis. The message wraps now and the block grows with it.
func TestErrorBlockWrapsInsteadOfCutting(t *testing.T) {
	model := testModel(t)
	model.err = &source.CredentialsError{
		Msg: "com-x: сайт просит пройти проверку браузера - свежие куки с com-x.life лежат в папке cookies/",
	}
	model.screen = screenDone

	for _, size := range [][2]int{{40, 12}, {60, 20}, {100, 32}} {
		model.width, model.height = size[0], size[1]
		frame := model.View()
		for _, line := range strings.Split(frame, "\n") {
			if width := ansi.StringWidth(line); width > size[0]-1 {
				t.Fatalf("%dx%d: line is %d wide: %q", size[0], size[1], width, line)
			}
			if strings.Contains(ansi.Strip(line), "…") && strings.Contains(ansi.Strip(line), "com-x.life") {
				t.Fatalf("%dx%d: the message was cut: %q", size[0], size[1], line)
			}
		}
		plain := strings.Join(strings.Fields(ansi.Strip(frame)), " ")
		if !strings.Contains(plain, "com-x.life") {
			t.Fatalf("%dx%d: the tail of the message is gone:\n%s", size[0], size[1], frame)
		}
		if strings.Count(frame, "\n") < 8 {
			t.Fatalf("%dx%d: the error block did not grow: %q", size[0], size[1], frame)
		}
	}
}

// A refused request is the case the user can fix, so the block says enter and enter really opens the
// field, and saving the cookies restarts the download that failed.
func TestCredentialErrorOffersTheCookieField(t *testing.T) {
	model := testModel(t)
	model.width, model.height = 100, 32
	model.err = &source.CredentialsError{Msg: "com-x: нужны свежие куки"}
	model.screen = screenDone
	if !strings.Contains(ansi.Strip(model.View()), "вставить свежие куки") {
		t.Fatalf("no hint in the error block:\n%s", model.View())
	}

	model.handleKey(keyOf("enter"))
	if model.screen != screenCookieInput {
		t.Fatalf("enter on a refused request opened screen %d, want the cookie field", model.screen)
	}
	if model.inputFor != model.src.Name() {
		t.Fatalf("the field belongs to %q, want %q", model.inputFor, model.src.Name())
	}

	model.fixCookie = true
	model.resume = &retry{link: "x", labels: []string{"1"}, chapters: 4,
		layout: build.LayoutVolumes, format: build.FormatEPUB}
	model.screen = screenCookieInput
	model.Update(cookieSavedMsg{name: model.src.Name(), count: 3})
	if model.screen != screenProgress {
		t.Fatalf("after saving the cookies the screen is %d, want the download again", model.screen)
	}
	if model.err != nil {
		t.Fatalf("the error survived the retry: %v", model.err)
	}
}

// A cookies.txt is pasted whole: tabs and line breaks have to survive the field, otherwise the
// export is collapsed into one line the parser rightly refuses.
func TestCookieFieldKeepsPastedExport(t *testing.T) {
	model := testModel(t)
	model.width, model.height = 100, 32
	model.inputFor = "ranobehub"
	model.openCookieField("")
	model.screen = screenCookieInput

	export := "# Netscape HTTP Cookie File\n" +
		"#HttpOnly_ranobehub.org\tFALSE\t/\tFALSE\t0\tcf_clearance\tabc\n" +
		"ranobehub.org\tFALSE\t/\tFALSE\t0\ttoken_rm\txyz"
	model.Update(tea.KeyMsg{Type: tea.KeyRunes, Paste: true, Runes: []rune(export)})

	value := model.area.Value()
	if strings.Contains(value, "\t") || strings.Contains(value, "\n") {
		t.Fatalf("the export was not folded into one header: %q", value)
	}
	for _, wanted := range []string{"cf_clearance=abc", "token_rm=xyz"} {
		if !strings.Contains(value, wanted) {
			t.Fatalf("%s is missing from the header %q", wanted, value)
		}
	}
	if model.err != nil {
		t.Fatalf("a valid export was refused: %v", model.err)
	}
	if !strings.Contains(ansi.Strip(model.View()), "cf_clearance=abc") {
		t.Fatalf("the header is not on screen:\n%s", model.View())
	}
}

// An export of another site is refused instead of writing an empty header over the source's file.
func TestCookieFieldRefusesAnotherSitesExport(t *testing.T) {
	model := testModel(t)
	model.width, model.height = 100, 32
	model.inputFor = "ranobehub"
	model.openCookieField("")
	model.screen = screenCookieInput

	export := "# Netscape HTTP Cookie File\nexample.com\tFALSE\t/\tFALSE\t0\tx\t1"
	model.Update(tea.KeyMsg{Type: tea.KeyRunes, Paste: true, Runes: []rune(export)})

	if model.err == nil {
		t.Fatalf("an export of another site was accepted: %q", model.area.Value())
	}
	if model.area.Value() != "" {
		t.Fatalf("the field kept %q", model.area.Value())
	}
}

// keyOf builds the key message bubbletea sends for one name.
func keyOf(name string) tea.KeyMsg {
	switch name {
	case "enter":
		return tea.KeyMsg{Type: tea.KeyEnter}
	case "esc":
		return tea.KeyMsg{Type: tea.KeyEsc}
	case "delete":
		return tea.KeyMsg{Type: tea.KeyDelete}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(name)}
}

// The news screen exists to pick something to download: a title without news, a finished title and
// an error are not rows of that list.
func TestNewsScreenListsOnlyTitlesWithNews(t *testing.T) {
	model := testModel(t)
	model.width, model.height = 100, 32
	model.screen = screenCheck
	model.reports = []check.Report{
		{Title: state.Title{Name: "С новым"}, New: []build.Volume{{Label: "5"}}},
		{Title: state.Title{Name: "Без нового"}},
		{Title: state.Title{Name: "Закончен"}, Skipped: "завершён"},
	}
	frame := ansi.Strip(model.View())
	if !strings.Contains(frame, "С новым") {
		t.Fatalf("a title with news is not listed:\n%s", frame)
	}
	for _, hidden := range []string{"Без нового", "Закончен"} {
		if strings.Contains(frame, hidden) {
			t.Fatalf("%q is listed without news:\n%s", hidden, frame)
		}
	}
	if !strings.Contains(frame, "завершённых пропущено: 1") {
		t.Fatalf("the frame does not say that a finished title was skipped:\n%s", frame)
	}
}

// Enter on a title takes it to the download with its new volumes already checked.
func TestNewsEnterPreselectsTheNewVolumes(t *testing.T) {
	model := testModel(t)
	model.screen = screenCheck
	model.reports = []check.Report{
		{Title: state.Title{Name: "Без нового"}},
		{Title: state.Title{Source: model.src.Name(), Name: "С новым"}, New: []build.Volume{{Label: "2"}}},
	}
	model.handleKey(keyOf("down"))
	model.handleKey(keyOf("enter"))
	if model.flow != "news" || model.link != "С новым" {
		t.Fatalf("flow = %q, link = %q", model.flow, model.link)
	}
	if len(model.preselect) != 1 || model.preselect[0] != "2" {
		t.Fatalf("preselect = %v, want volume 2", model.preselect)
	}
}

// After a download that started from the news list, esc goes back to that list, not to the menu.
func TestDoneReturnsToTheNewsList(t *testing.T) {
	model := testModel(t)
	model.flow = "news"
	model.screen = screenDone
	model.handleKey(keyOf("esc"))
	if model.screen != screenCheck {
		t.Fatalf("screen = %d, want the news list", model.screen)
	}

	model.flow = ""
	model.screen = screenDone
	model.handleKey(keyOf("esc"))
	if model.screen != screenMenu {
		t.Fatalf("a plain download must return to the menu, got screen %d", model.screen)
	}
}

// The update question goes back to the format, not forward into a download.
func TestUpdateScreenEscGoesBackToFormat(t *testing.T) {
	model := testModel(t)
	model.width, model.height = 100, 32
	model.screen = screenUpdate
	model.updates = []string{app.UpdateAppend, app.UpdateRebuild}
	frame := ansi.Strip(model.View())
	for _, want := range []string{"дописать в существующий файл", "пересобрать файл целиком"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("no %q in the question:\n%s", want, frame)
		}
	}
	model.handleKey(keyOf("esc"))
	if model.screen != screenFormat {
		t.Fatalf("esc left the question to screen %d, want the format", model.screen)
	}
}

// s in the titles screen cycles the title's own verdict, and the site is not asked about a title
// the user marked as finished.
func TestTitlesKeyMarksATitleFinished(t *testing.T) {
	model := testModel(t)
	model.app.State.Upsert(state.Title{Source: model.src.Name(), Slug: "1--x", Name: "Тест", Status: "Продолжается"})
	model.screen = screenTitles

	model.handleKey(keyOf("s"))
	title := model.app.State.Find(model.src.Name(), "1--x")
	if title.Ended == nil || !*title.Ended {
		t.Fatalf("the first press did not mark the title finished: %+v", title.Ended)
	}
	if reason := check.SkipReason(*title); reason == "" {
		t.Fatal("a finished title is still checked")
	}

	model.handleKey(keyOf("s"))
	title = model.app.State.Find(model.src.Name(), "1--x")
	if title.Ended == nil || *title.Ended {
		t.Fatalf("the second press did not say the title is ongoing: %+v", title.Ended)
	}

	model.handleKey(keyOf("s"))
	title = model.app.State.Find(model.src.Name(), "1--x")
	if title.Ended != nil {
		t.Fatalf("the third press did not hand the decision back to the site: %+v", title.Ended)
	}
}

// threeTitles builds a model with three tracked titles: two of one source, one of another, and
// only the third has a file on the disk.
func threeTitles(t *testing.T) *Model {
	t.Helper()
	model := testModel(t)
	model.app.State.Titles = []state.Title{
		{Source: "ranobelib", Slug: "1--yabloko", Name: "Яблоко", Volumes: []state.Volume{}},
		{Source: "ranobehub", Slug: "2--arbuz", Name: "арбуз", Volumes: []state.Volume{}},
		{Source: "ranobelib", Slug: "3--banan", Name: "Банан", Volumes: []state.Volume{{Label: "1", Chapters: 2, File: "Том 01.epub"}}},
	}
	folder := filepath.Join(model.app.Config.OutPath(), pipeline.SafeName("Банан"))
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "Том 01.epub"), []byte("epub"), 0o644); err != nil {
		t.Fatal(err)
	}
	model.pickTitles = model.app.State.Titles
	return model
}

func namesOf(titles []state.Title) []string {
	out := make([]string, 0, len(titles))
	for _, title := range titles {
		out = append(out, title.Name)
	}
	return out
}

// "/" filters a title list by a piece of the name, and the filter works the same in both lists:
// "мои тайтлы" and the download picker.
func TestSearchFiltersBothTitleLists(t *testing.T) {
	for _, screen := range []screen{screenTitles, screenPick} {
		model := threeTitles(t)
		model.screen = screen

		model.handleKey(keyOf("/"))
		if !model.searching {
			t.Fatalf("screen %d: / did not open the search line", screen)
		}
		for _, r := range "арб" {
			model.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		}
		visible := namesOf(model.viewedTitles())
		if len(visible) != 1 || visible[0] != "арбуз" {
			t.Fatalf("screen %d: filter left %v, want only арбуз", screen, visible)
		}
		model.width, model.height = 100, 32
		if frame := ansi.Strip(model.View()); !strings.Contains(frame, "арб") || !strings.Contains(frame, "сортировка: имя") {
			t.Fatalf("screen %d: the frame does not show the search being typed:\n%s", screen, frame)
		}

		// Enter keeps the filter, esc on the list drops it, the second esc leaves the list.
		model.handleKey(keyOf("enter"))
		if model.searching || len(model.viewedTitles()) != 1 {
			t.Fatalf("screen %d: enter lost the filter", screen)
		}
		if frame := ansi.Strip(model.View()); !strings.Contains(frame, "поиск: арб") {
			t.Fatalf("screen %d: the frame does not show the kept filter:\n%s", screen, frame)
		}
		model.handleKey(keyOf("esc"))
		if len(model.viewedTitles()) != 3 || model.screen != screen {
			t.Fatalf("screen %d: esc did not clear the filter in place (screen %d, %d titles)", screen, model.screen, len(model.viewedTitles()))
		}
		model.handleKey(keyOf("esc"))
		if model.screen != screenMenu {
			t.Fatalf("screen %d: the second esc left to %d, want the menu", screen, model.screen)
		}
	}
}

// f cycles the order: имя → источник → с файлами. "С файлами" looks at the disk, not at the record:
// the title without a local file goes below the one whose epub is really there.
func TestSortKeyCyclesTheOrder(t *testing.T) {
	model := threeTitles(t)
	model.screen = screenTitles

	if got := namesOf(model.viewedTitles()); got[0] != "арбуз" || got[1] != "Банан" || got[2] != "Яблоко" {
		t.Fatalf("by name = %v", got)
	}
	model.handleKey(keyOf("f"))
	if model.sortBy != sortBySource {
		t.Fatalf("first f gave sort %d, want the source", model.sortBy)
	}
	got := namesOf(model.viewedTitles())
	// ranobehub < ranobelib; inside ranobelib it is the name order again.
	if got[0] != "арбуз" || got[1] != "Банан" || got[2] != "Яблоко" {
		t.Fatalf("by source = %v", got)
	}
	// Make the source order differ from the name order, so the test cannot pass by accident.
	model.app.State.Titles[0].Source = "ranobehub"
	model.app.State.Titles[1].Source = "ranobelib"
	got = namesOf(model.viewedTitles())
	if got[0] != "Яблоко" || got[1] != "арбуз" || got[2] != "Банан" {
		t.Fatalf("by source = %v, want Яблоко, арбуз, Банан", got)
	}

	model.handleKey(keyOf("f"))
	if model.sortBy != sortByLocal {
		t.Fatalf("second f gave sort %d, want local files first", model.sortBy)
	}
	got = namesOf(model.viewedTitles())
	if got[0] != "Банан" {
		t.Fatalf("by local files = %v, want Банан first", got)
	}
	model.width, model.height = 100, 32
	if frame := ansi.Strip(model.View()); !strings.Contains(frame, "сортировка: с файлами") {
		t.Fatalf("the frame does not show the order:\n%s", frame)
	}

	model.handleKey(keyOf("f"))
	if model.sortBy != sortByName {
		t.Fatalf("third f gave sort %d, want the name again", model.sortBy)
	}
}

// d and Delete open the question over the list; enter does what the picked line says, and the
// cursor lands inside the list that is left.
func TestDeleteKeyRemovesFromBothLists(t *testing.T) {
	model := threeTitles(t)
	model.screen = screenTitles
	for i, title := range model.viewedTitles() {
		if title.Name == "Банан" {
			model.titleCursor = i
		}
	}
	if got := model.viewedTitles()[model.titleCursor].Name; got != "Банан" {
		t.Fatalf("the cursor is on %q, want Банан", got)
	}

	model.handleKey(keyOf("d"))
	if model.screen != screenDelete {
		t.Fatalf("d left to screen %d, want the delete question", model.screen)
	}
	model.width, model.height = 100, 32
	frame := ansi.Strip(model.View())
	for _, want := range []string{"удаление", "только локальные файлы и папку", "только из базы (state.json)", "и локально, и из базы"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("no %q in the question:\n%s", want, frame)
		}
	}

	// First line: files only, the record stays.
	model.handleKey(keyOf("enter"))
	if model.screen != screenTitles {
		t.Fatalf("after the answer the screen is %d, want the titles", model.screen)
	}
	folder := filepath.Join(model.app.Config.OutPath(), pipeline.SafeName("Банан"))
	if _, err := os.Stat(folder); err == nil {
		t.Fatalf("folder %s is still there", folder)
	}
	if model.app.State.Find("ranobelib", "3--banan") == nil {
		t.Fatal("the record is gone, want it kept after deleting files only")
	}

	// The picker asks the same question, and "both" drops folder and record.
	model.screen = screenPick
	for i, title := range model.viewedTitles() {
		if title.Name == "арбуз" {
			model.pickCursor = i
		}
	}
	model.handleKey(keyOf("delete"))
	if model.screen != screenDelete {
		t.Fatalf("Delete left to screen %d, want the question", model.screen)
	}
	model.handleKey(keyOf("j"))
	model.handleKey(keyOf("j"))
	model.handleKey(keyOf("enter"))
	if model.screen != screenPick {
		t.Fatalf("after the answer the screen is %d, want the picker", model.screen)
	}
	if model.app.State.Find("ranobehub", "2--arbuz") != nil {
		t.Fatal("the record is still in the state after deleting both")
	}
	if len(model.pickTitles) != 2 {
		t.Fatalf("the picker still holds %d titles, want 2", len(model.pickTitles))
	}
	if model.pickCursor > len(model.viewedTitles())-1 {
		t.Fatalf("the cursor %d is outside the %d titles left", model.pickCursor, len(model.viewedTitles()))
	}
}
