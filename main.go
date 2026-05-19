package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

const (
	requestTimeout  = 30 * time.Second
	collectionsFile = "collections.json"
)

var methods = []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"}

type focus int

const (
	focusSidebar focus = iota
	focusURL
	focusRequestTab
	focusResponse
)

type requestTab int

const (
	tabHeaders requestTab = iota
	tabBody
)

type responseTab int

const (
	responseBody responseTab = iota
	responseHeaders
)

type promptMode int

const (
	promptNone promptMode = iota
	promptCollection
	promptRequest
	promptRenameCollection
	promptRenameRequest
	promptDeleteCollection
	promptDeleteRequest
	promptHeader
	promptBearer
	promptHistory
)

type headerPair struct {
	Key   string
	Value string
}

type savedRequest struct {
	Name    string
	Method  string
	URL     string
	Headers string
	Body    string
	View    string `json:",omitempty"`
}

type collection struct {
	Name     string
	Requests []savedRequest
}

type appState struct {
	Collections    []collection
	LastCollection int
	LastRequest    int
	History        []requestHistory `json:",omitempty"`
}

type requestHistory struct {
	Request  savedRequest
	Status   string
	Duration time.Duration
	Size     int
	SentAt   time.Time
}

type sidebarRow struct {
	collection int
	request    int
	isRequest  bool
}

type responseMsg struct {
	request  savedRequest
	status   string
	headers  http.Header
	body     string
	size     int
	duration time.Duration
	err      error
}

type model struct {
	methodIndex    int
	activeTab      requestTab
	responseTab    responseTab
	nameInput      textinput.Model
	urlInput       textinput.Model
	promptInput    textinput.Model
	promptValue    textinput.Model
	headerRows     []headerPair
	headerIndex    int
	editHeader     int
	body           textarea.Model
	response       viewport.Model
	respStatus     string
	respHeaders    string
	respBody       string
	collections    []collection
	history        []requestHistory
	historyIndex   int
	selectedRow    int
	lastCollection int
	lastRequest    int
	focus          focus
	width          int
	height         int
	loading        bool
	message        string
	showHelp       bool
	promptMode     promptMode
}

type layout struct {
	sidebarOuter  int
	requestOuter  int
	responseOuter int
	sidebarWidth  int
	requestWidth  int
	responseWidth int
	mainHeight    int
	contentHeight int
	inputWidth    int
	tabWidth      int
	tabHeight     int
}

var (
	panelStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("#313244")).
			Background(lipgloss.Color("#1e1e2e"))

	focusedPanelStyle   = panelStyle.BorderForeground(lipgloss.Color("#89b4fa"))
	modalStyle          = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("#cba6f7")).Background(lipgloss.Color("#181825")).Padding(1, 2)
	sectionStyle        = lipgloss.NewStyle().Border(lipgloss.NormalBorder()).BorderForeground(lipgloss.Color("#313244")).Background(lipgloss.Color("#181825"))
	focusedSectionStyle = sectionStyle.BorderForeground(lipgloss.Color("#89b4fa"))

	labelStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("#89b4fa")).Bold(true)
	mutedStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("#6c7086"))
	selectedStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("#1e1e2e")).Background(lipgloss.Color("#89b4fa"))
	focusedRowStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#cba6f7")).
			Padding(0, 1)
	focusedLabelStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#11111b")).Bold(true)
	cursorStyle       = lipgloss.NewStyle().Foreground(lipgloss.Color("#11111b")).Background(lipgloss.Color("#f5c2e7"))
	errorStyle        = lipgloss.NewStyle().Foreground(lipgloss.Color("#f38ba8"))
	successStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("#a6e3a1"))
	jsonKeyStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("#89b4fa"))
	jsonStrStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("#a6e3a1"))
	jsonNumStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("#fab387"))
	jsonBoolStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("#cba6f7"))
	jsonNullStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("#6c7086"))
	jsonPuncStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("#9399b2"))
	tabStyle          = lipgloss.NewStyle().Padding(0, 1).Foreground(lipgloss.Color("#6c7086"))
	activeTabStyle    = lipgloss.NewStyle().
				Padding(0, 1).
				Foreground(lipgloss.Color("#1e1e2e")).
				Background(lipgloss.Color("#89b4fa"))
	inactiveActiveTabStyle = lipgloss.NewStyle().
				Padding(0, 1).
				Foreground(lipgloss.Color("#cdd6f4")).
				Background(lipgloss.Color("#313244"))
	footerKeyStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#1e1e2e")).Background(lipgloss.Color("#cba6f7")).Padding(0, 1)
	footerStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("#9399b2"))
)

func initialModel() model {
	name := textinput.New()
	name.Placeholder = "Request name"
	name.Prompt = ""
	name.SetValue("Untitled Request")
	name.Blur()

	url := textinput.New()
	url.Placeholder = "https://api.example.com/resource"
	url.Prompt = ""
	url.Blur()

	prompt := textinput.New()
	prompt.Placeholder = "Name"
	prompt.Prompt = ""
	prompt.Blur()

	promptValue := textinput.New()
	promptValue.Placeholder = "Value"
	promptValue.Prompt = ""
	promptValue.Blur()

	body := textarea.New()
	body.Placeholder = "{\n  \"hello\": \"world\"\n}"
	body.ShowLineNumbers = false
	body.Blur()

	resp := viewport.New(0, 0)
	resp.SetContent(mutedStyle.Render("Response will appear here. Press s to send."))

	state, err := loadAppState()
	message := "art - Api Requests in Terminal"
	if err != nil {
		message = errorStyle.Render(err.Error())
	}

	m := model{
		nameInput:      name,
		urlInput:       url,
		promptInput:    prompt,
		promptValue:    promptValue,
		headerRows:     []headerPair{{Key: "Content-Type", Value: "application/json"}},
		editHeader:     -1,
		body:           body,
		response:       resp,
		collections:    state.Collections,
		history:        trimHistory(state.History),
		lastCollection: state.LastCollection,
		lastRequest:    state.LastRequest,
		focus:          focusSidebar,
		message:        message,
	}
	m.restoreLastRequest()
	return m
}

func (m model) Init() tea.Cmd {
	return nil
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.resizeInputs()
		return m, nil
	case responseMsg:
		m.loading = false
		if msg.err != nil {
			m.message = errorStyle.Render(msg.err.Error())
			m.response.SetContent(errorStyle.Render(msg.err.Error()))
			return m, nil
		}

		meta := fmt.Sprintf("%s  %s", msg.duration.Round(time.Millisecond), formatBytes(msg.size))
		m.message = successStyle.Render(fmt.Sprintf("%s in %s", msg.status, meta))
		m.respStatus = fmt.Sprintf("%s  %s", msg.status, meta)
		m.respBody = msg.body
		m.respHeaders = formatHeaders(msg.headers)
		m.responseTab = responseBody
		m.addHistory(msg)
		m.updateResponseViewport()
		m.response.GotoTop()
		return m, nil
	case tea.KeyMsg:
		key := msg.String()
		if m.promptMode != promptNone {
			if m.promptMode == promptHistory {
				switch key {
				case "esc", "ctrl+c":
					m.closePrompt()
				case "enter":
					m.restoreHistoryRequest()
				case "j", "down":
					m.moveHistorySelection(1)
				case "k", "up":
					m.moveHistorySelection(-1)
				}
				return m, nil
			}
			switch key {
			case "esc", "ctrl+c":
				m.closePrompt()
				return m, nil
			case "enter":
				m.confirmPrompt()
				return m, nil
			case "tab", "shift+tab":
				if m.promptMode == promptHeader {
					m.toggleHeaderPromptField()
				}
				return m, nil
			}
			var cmd tea.Cmd
			if m.promptMode == promptHeader && m.promptValue.Focused() {
				m.promptValue, cmd = m.promptValue.Update(msg)
			} else {
				m.promptInput, cmd = m.promptInput.Update(msg)
			}
			return m, cmd
		}

		if m.isEditing() {
			switch key {
			case "esc":
				m.stopEditing()
				return m, nil
			case "ctrl+s":
				if m.loading {
					return m, nil
				}
				m.stopEditing()
				m.loading = true
				return m, m.sendRequest()
			case "tab":
				if m.focus == focusRequestTab && m.activeTab == tabBody {
					m.body.InsertString("\t")
					m.autosaveSelectedRequest()
					return m, nil
				}
				m.stopEditing()
				m.moveFocus(false)
				return m, nil
			case "shift+tab":
				m.stopEditing()
				m.moveFocus(true)
				return m, nil
			}

			var cmd tea.Cmd
			switch m.focus {
			case focusURL:
				m.urlInput, cmd = m.urlInput.Update(msg)
			case focusRequestTab:
				if m.activeTab == tabBody {
					m.body, cmd = m.body.Update(msg)
				}
			}
			m.autosaveSelectedRequest()
			return m, cmd
		}

		switch key {
		case "q", "ctrl+c":
			return m, tea.Quit
		case "?":
			m.showHelp = !m.showHelp
			return m, nil
		case "left":
			m.moveFocus(true)
			return m, nil
		case "l", "right", "tab":
			m.moveFocus(false)
			return m, nil
		case "shift+tab":
			m.moveFocus(true)
			return m, nil
		case "j", "down":
			m.moveSelection(1)
			return m, nil
		case "k", "up":
			m.moveSelection(-1)
			return m, nil
		case "g":
			m.jumpTop()
			return m, nil
		case "G":
			m.jumpBottom()
			return m, nil
		case "enter":
			if m.focus == focusSidebar {
				m.loadSelectedRequest()
			} else {
				m.startEditing()
			}
			return m, nil
		case "e":
			if m.focus == focusSidebar {
				m.openRenamePrompt()
			} else {
				m.startEditing()
			}
			return m, nil
		case "n":
			if m.focus == focusSidebar {
				m.openPrompt(promptRequest)
			}
			return m, nil
		case "u":
			m.focus = focusURL
			m.startEditing()
			return m, nil
		case "a":
			if m.focus == focusRequestTab && m.activeTab == tabHeaders {
				m.openHeaderPrompt(-1)
			} else {
				m.activeTab = tabHeaders
				m.focus = focusRequestTab
				m.autosaveSelectedRequest()
			}
			return m, nil
		case "B":
			if m.focus == focusRequestTab && m.activeTab == tabHeaders {
				m.openPrompt(promptBearer)
			}
			return m, nil
		case "h":
			m.selectHeadersTab()
			return m, nil
		case "b":
			m.selectBodyTab()
			return m, nil
		case "t":
			m.toggleTab()
			return m, nil
		case "r":
			m.openHistoryPrompt()
			return m, nil
		case "m":
			m.methodIndex = (m.methodIndex + 1) % len(methods)
			m.autosaveSelectedRequest()
			return m, nil
		case "M":
			m.methodIndex = (m.methodIndex - 1 + len(methods)) % len(methods)
			m.autosaveSelectedRequest()
			return m, nil
		case "C":
			if m.focus == focusSidebar {
				m.openPrompt(promptCollection)
			}
			return m, nil
		case "d", "delete", "backspace":
			if m.focus == focusSidebar {
				m.openDeletePrompt()
			} else if m.focus == focusRequestTab && m.activeTab == tabHeaders {
				m.deleteSelectedHeader()
			}
			return m, nil
		case "s":
			if m.loading {
				return m, nil
			}
			m.loading = true
			return m, m.sendRequest()
		}
	}

	return m, nil
}

func (m model) View() string {
	if m.width == 0 || m.height == 0 {
		return ""
	}

	l := m.layout()
	main := m.renderSharedFrame(l)
	if m.promptMode != promptNone {
		main = m.renderPrompt()
	}

	return lipgloss.JoinVertical(lipgloss.Left, main, m.renderFooter())
}

func (m *model) resizeInputs() {
	l := m.layout()
	m.nameInput.Width = l.inputWidth
	m.urlInput.Width = l.inputWidth
	promptWidth := max(1, min(42, max(20, m.width/3))-8)
	m.promptInput.Width = promptWidth
	m.promptValue.Width = promptWidth
	m.body.SetWidth(l.tabWidth)
	m.body.SetHeight(l.tabHeight)
	m.response.Width = max(1, l.responseWidth)
	m.response.Height = max(1, l.contentHeight-2)
}

func (m model) layout() layout {
	width := max(40, m.width)
	height := max(12, m.height)
	mainHeight := max(6, height-1)
	contentWidth := max(3, width-4)
	sidebarWidth := clamp(width/4, 14, 34)
	if width < 90 {
		sidebarWidth = min(22, max(12, width/3-2))
	}
	sidebarWidth = min(sidebarWidth, max(1, contentWidth-2))
	remaining := max(2, contentWidth-sidebarWidth)
	requestWidth := max(1, remaining/2)
	responseWidth := max(1, contentWidth-sidebarWidth-requestWidth)
	sidebarOuter := sidebarWidth + 2
	requestOuter := requestWidth + 1
	responseOuter := responseWidth + 1
	contentHeight := max(4, mainHeight-2)
	inputWidth := max(1, requestWidth-12)
	tabWidth := max(1, requestWidth)
	tabHeight := max(1, contentHeight-8)

	return layout{
		sidebarOuter:  sidebarOuter,
		requestOuter:  requestOuter,
		responseOuter: responseOuter,
		sidebarWidth:  sidebarWidth,
		requestWidth:  requestWidth,
		responseWidth: responseWidth,
		mainHeight:    mainHeight,
		contentHeight: contentHeight,
		inputWidth:    inputWidth,
		tabWidth:      tabWidth,
		tabHeight:     tabHeight,
	}
}

func (m model) renderSharedFrame(l layout) string {
	sidebar := strings.Split(m.renderSidebar(l.sidebarWidth, l.contentHeight), "\n")
	request := strings.Split(m.renderRequestPane(l.requestWidth, l.contentHeight), "\n")
	response := strings.Split(m.renderResponse(l.responseWidth, l.contentHeight), "\n")

	sidebarFocused := m.focus == focusSidebar
	requestFocused := m.focus == focusURL || m.focus == focusRequestTab
	responseFocused := m.focus == focusResponse

	rows := []string{
		m.frameCorner("┌", sidebarFocused) + m.frameHorizontal(l.sidebarWidth, sidebarFocused) + m.frameCorner("┬", sidebarFocused || requestFocused) + m.frameHorizontal(l.requestWidth, requestFocused) + m.frameCorner("┬", requestFocused || responseFocused) + m.frameHorizontal(l.responseWidth, responseFocused) + m.frameCorner("┐", responseFocused),
	}
	for i := 0; i < l.contentHeight; i++ {
		rows = append(rows,
			m.frameVertical(sidebarFocused)+frameContent(sidebar, i, l.sidebarWidth)+
				m.frameVertical(sidebarFocused || requestFocused)+frameContent(request, i, l.requestWidth)+
				m.frameVertical(requestFocused || responseFocused)+frameContent(response, i, l.responseWidth)+
				m.frameVertical(responseFocused),
		)
	}
	rows = append(rows, m.frameCorner("└", sidebarFocused)+m.frameHorizontal(l.sidebarWidth, sidebarFocused)+m.frameCorner("┴", sidebarFocused || requestFocused)+m.frameHorizontal(l.requestWidth, requestFocused)+m.frameCorner("┴", requestFocused || responseFocused)+m.frameHorizontal(l.responseWidth, responseFocused)+m.frameCorner("┘", responseFocused))
	return strings.Join(rows, "\n")
}

func frameContent(lines []string, index, width int) string {
	if index >= len(lines) {
		return strings.Repeat(" ", max(1, width))
	}
	return truncateDisplay(lines[index], width)
}

func (m model) frameHorizontal(width int, focused bool) string {
	return m.frameBorder(strings.Repeat("─", max(1, width)), focused)
}

func (m model) frameVertical(focused bool) string {
	return m.frameBorder("│", focused)
}

func (m model) frameCorner(char string, focused bool) string {
	return m.frameBorder(char, focused)
}

func (m model) frameBorder(value string, focused bool) string {
	color := lipgloss.Color("#313244")
	if focused {
		color = lipgloss.Color("#89b4fa")
	}
	return lipgloss.NewStyle().Foreground(color).Render(value)
}

func (m model) renderSidebar(width, height int) string {
	rows := m.sidebarRows()
	lines := []string{labelStyle.Render("art") + mutedStyle.Render(" / collections")}
	for i, row := range rows {
		if len(lines) >= height {
			break
		}

		var line string
		if row.isRequest {
			req := m.collections[row.collection].Requests[row.request]
			line = "  " + req.Method + " " + req.Name
		} else {
			line = "/ " + m.collections[row.collection].Name
		}

		line = truncateDisplay(line, width)
		if i == m.selectedRow {
			line = selectedStyle.Width(width).Render(line)
		}
		lines = append(lines, line)
	}

	if len(rows) == 0 {
		lines = append(lines, "", mutedStyle.Render("No collections yet"))
	}
	return strings.Join(lines, "\n")
}

func (m model) renderRequestPane(width, height int) string {
	method := methodStyle(methods[m.methodIndex])
	return m.renderSharedRequestBox(width, height, method, m.activeEditorView())
}

func (m model) renderSharedRequestBox(width, height int, method, editor string) string {
	lineWidth := max(1, width)
	innerHeight := max(1, height)

	rows := []string{
		m.sectionLine("Name", m.nameInput.Value(), lineWidth, false),
		m.dividerLine(lineWidth, m.focus == focusURL),
		m.sectionLine(method, m.urlInput.View(), lineWidth, m.focus == focusURL),
		m.dividerLine(lineWidth, m.focus == focusURL || m.focus == focusRequestTab),
		m.sectionLine(m.renderTabs(), "", lineWidth, m.focus == focusRequestTab),
	}

	editorRows := strings.Split(editor, "\n")
	remaining := max(0, innerHeight-len(rows))
	for i := 0; i < remaining; i++ {
		content := ""
		if i < len(editorRows) {
			content = editorRows[i]
		}
		rows = append(rows, truncateDisplay(content, lineWidth))
	}
	return strings.Join(rows, "\n")
}

func (m model) sectionLine(label, value string, width int, focused bool) string {
	line := label
	if value != "" {
		line += " " + value
	}
	if focused {
		line = labelStyle.Render(line)
	}
	return truncateDisplay(line, width)

}

func (m model) dividerLine(width int, focused bool) string {
	color := lipgloss.Color("#313244")
	if focused {
		color = lipgloss.Color("#89b4fa")
	}
	return lipgloss.NewStyle().Foreground(color).Render(strings.Repeat("─", max(1, width)))
}

func (m model) renderSection(title, content string, width, height int, focused bool) string {
	style := sectionStyle
	if focused {
		style = focusedSectionStyle
	}
	style = style.Width(max(1, width-2))
	if height > 0 {
		style = style.Height(max(1, height-2))
	}
	renderedTitle := labelStyle.Render(title)
	if strings.Contains(title, "\x1b") {
		renderedTitle = title
	}
	return style.Render(renderedTitle + "\n" + content)
}

func (m model) renderPrompt() string {
	modalWidth := min(52, max(28, m.width-8))
	contentWidth := max(1, modalWidth-4)
	title := "New Collection"
	detail := "Create a collection for grouping requests."
	switch m.promptMode {
	case promptRequest:
		title = "New Request"
		detail = "Create a saved request in the selected collection."
	case promptRenameCollection:
		title = "Rename Collection"
		detail = "Update the selected collection name."
	case promptRenameRequest:
		title = "Rename Request"
		detail = "Update the selected request name."
	case promptDeleteCollection:
		title = "Delete Collection"
		detail = "Delete the selected collection and all saved requests?"
	case promptDeleteRequest:
		title = "Delete Request"
		detail = "Delete the selected saved request?"
	case promptHeader:
		title = "Header"
		detail = "Add or edit a request header."
	case promptBearer:
		title = "Bearer Auth"
		detail = "Paste a bearer token. The Authorization header will be updated."
	case promptHistory:
		title = "Request History"
		detail = "Restore a recently sent request snapshot."
	}
	lines := []string{
		labelStyle.Render(title),
		mutedStyle.Render(detail),
		"",
	}
	if m.promptMode == promptHeader {
		lines = append(lines,
			m.promptSectionLine("Key", m.promptInput.View(), contentWidth, m.promptInput.Focused()),
			m.dividerLine(contentWidth, m.promptInput.Focused() || m.promptValue.Focused()),
			m.promptSectionLine("Value", m.promptValue.View(), contentWidth, m.promptValue.Focused()),
			"",
		)
	} else if m.promptMode == promptHistory {
		lines = append(lines, m.renderHistoryRows(contentWidth)...)
		lines = append(lines, "")
	} else if !m.promptMode.isDelete() {
		lines = append(lines, m.promptInput.View(), "")
	}
	lines = append(lines, mutedStyle.Render("enter confirm  esc cancel"))
	box := modalStyle.Width(modalWidth).Render(strings.Join(lines, "\n"))
	return lipgloss.Place(m.width, m.height-1, lipgloss.Center, lipgloss.Center, box, lipgloss.WithWhitespaceChars(" "), lipgloss.WithWhitespaceForeground(lipgloss.Color("#1e1e2e")))
}

func (m model) activeEditorView() string {
	if m.activeTab == tabHeaders {
		return m.renderHeadersView()
	}
	if m.body.Focused() {
		return colorizeJSONWithCursor(m.body.Value(), m.bodyCursorOffset())
	}
	return colorizeJSON(m.body.Value())
}

func (m model) renderHeadersView() string {
	if len(m.headerRows) == 0 {
		return mutedStyle.Render("No headers. Press a to add, B for bearer auth.")
	}
	lines := make([]string, 0, len(m.headerRows))
	for i, header := range m.headerRows {
		line := fmt.Sprintf("%s: %s", header.Key, header.Value)
		if i == m.headerIndex && m.focus == focusRequestTab && m.activeTab == tabHeaders {
			line = focusedRowStyle.Width(max(1, m.layout().tabWidth-2)).Render("> " + line)
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

func (m model) bodyCursorOffset() int {
	line := m.body.Line()
	info := m.body.LineInfo()
	col := info.StartColumn + info.ColumnOffset
	lines := strings.Split(m.body.Value(), "\n")
	if line >= len(lines) {
		return len(m.body.Value())
	}
	offset := 0
	for i := 0; i < line; i++ {
		offset += len(lines[i]) + 1
	}
	return clamp(offset+col, 0, len(m.body.Value()))
}

func (m model) renderTabs() string {
	headers := tabStyle.Render("Headers")
	body := tabStyle.Render("Body")
	activeStyle := inactiveActiveTabStyle
	if m.focus == focusRequestTab {
		activeStyle = activeTabStyle
	}
	if m.activeTab == tabHeaders {
		headers = activeStyle.Render("Headers")
	} else {
		body = activeStyle.Render("Body")
	}
	return headers + " " + body
}

func (m model) renderResponse(width, height int) string {
	lineWidth := max(1, width)
	rows := []string{
		labelStyle.Render("Response") + " " + m.renderResponseTabs(),
		m.dividerLine(lineWidth, m.focus == focusResponse),
	}
	responseRows := strings.Split(m.response.View(), "\n")
	remaining := max(0, height-len(rows))
	for i := 0; i < remaining; i++ {
		content := ""
		if i < len(responseRows) {
			content = responseRows[i]
		}
		rows = append(rows, truncateDisplay(content, lineWidth))
	}
	return strings.Join(rows, "\n")
}

func (m model) renderResponseTabs() string {
	body := tabStyle.Render("Body")
	headers := tabStyle.Render("Headers")
	activeStyle := inactiveActiveTabStyle
	if m.focus == focusResponse {
		activeStyle = activeTabStyle
	}
	if m.responseTab == responseBody {
		body = activeStyle.Render("Body")
	} else {
		headers = activeStyle.Render("Headers")
	}
	return body + " " + headers
}

func (m model) renderFooter() string {
	return footerStyle.Render(strings.Join(m.footerParts(), "  "))
}

func (m model) footerParts() []string {
	if m.promptMode != promptNone {
		if m.promptMode == promptHistory {
			return []string{keyHint("enter", "restore"), keyHint("esc", "cancel"), keyHint("j/k", "select")}
		}
		return []string{keyHint("enter", "confirm"), keyHint("esc", "cancel")}
	}
	if m.isEditing() {
		if m.focus == focusRequestTab && m.activeTab == tabBody {
			return []string{keyHint("tab", "indent"), keyHint("esc", "normal"), keyHint("ctrl+s", "send")}
		}
		return []string{keyHint("esc", "normal"), keyHint("tab", "next pane"), keyHint("ctrl+s", "send")}
	}
	if m.showHelp {
		return []string{keyHint("tab/l", "next pane"), keyHint("left", "prev pane"), keyHint("j/k", "move"), keyHint("h/b", "headers/body"), keyHint("a", "add header"), keyHint("B", "bearer"), keyHint("r", "history"), keyHint("s", "send"), keyHint("q", "quit")}
	}

	switch m.focus {
	case focusSidebar:
		return []string{keyHint("n", "new request"), keyHint("C", "new collection"), keyHint("e", "rename"), keyHint("d", "delete"), keyHint("enter", "load"), keyHint("j/k", "select"), keyHint("r", "history")}
	case focusURL:
		return []string{keyHint("u/e", "edit URL"), keyHint("m/M", "method"), keyHint("h/b", "tabs"), keyHint("r", "history"), keyHint("s", "send")}
	case focusRequestTab:
		if m.activeTab == tabHeaders {
			return []string{keyHint("a", "add"), keyHint("e", "edit"), keyHint("d", "delete"), keyHint("B", "bearer"), keyHint("j/k", "select"), keyHint("b", "body"), keyHint("r", "history")}
		}
		return []string{keyHint("h", "headers"), keyHint("e", "edit"), keyHint("tab", "indent/edit"), keyHint("r", "history"), keyHint("s", "send")}
	case focusResponse:
		return []string{keyHint("b", "body"), keyHint("h", "headers"), keyHint("j/k", "scroll"), keyHint("g/G", "top/bottom"), keyHint("tab", "collections"), keyHint("r", "history")}
	default:
		return []string{keyHint("?", "help")}
	}
}

func keyHint(key, label string) string {
	return footerKeyStyle.Render(key) + " " + label
}

func (m model) renderHistoryRows(width int) []string {
	if len(m.history) == 0 {
		return []string{mutedStyle.Render("No sent requests yet.")}
	}
	rows := make([]string, 0, len(m.history))
	for i, item := range m.history {
		line := fmt.Sprintf("%s  %s  %s  %s %s", item.Status, item.Duration.Round(time.Millisecond), formatBytes(item.Size), item.Request.Method, item.Request.URL)
		line = truncateDisplay(line, width)
		if i == m.historyIndex {
			line = selectedStyle.Width(width).Render(line)
		}
		rows = append(rows, line)
	}
	return rows
}

func (m model) promptSectionLine(label, value string, width int, focused bool) string {
	line := mutedStyle.Render(label) + " " + value
	if focused {
		line = labelStyle.Render(label) + " " + value
	}
	return truncateDisplay(line, width)
}

func (p promptMode) isDelete() bool {
	return p == promptDeleteCollection || p == promptDeleteRequest
}

func methodStyle(method string) string {
	switch method {
	case "GET":
		return lipgloss.NewStyle().Foreground(lipgloss.Color("#89b4fa")).Bold(true).Render(method)
	case "POST":
		return lipgloss.NewStyle().Foreground(lipgloss.Color("#a6e3a1")).Bold(true).Render(method)
	case "PUT", "PATCH":
		return lipgloss.NewStyle().Foreground(lipgloss.Color("#fab387")).Bold(true).Render(method)
	case "DELETE":
		return lipgloss.NewStyle().Foreground(lipgloss.Color("#f38ba8")).Bold(true).Render(method)
	default:
		return mutedStyle.Render(method)
	}
}

func (m model) isEditing() bool {
	return m.urlInput.Focused() || m.body.Focused()
}

func (m *model) startEditing() {
	m.stopEditing()
	switch m.focus {
	case focusSidebar:
		m.loadSelectedRequest()
	case focusURL:
		m.urlInput.Focus()
	case focusRequestTab:
		if m.activeTab == tabHeaders {
			m.openHeaderPrompt(m.headerIndex)
		} else {
			m.body.Focus()
		}
	case focusResponse:
		m.focus = focusRequestTab
		if m.activeTab == tabHeaders {
			m.openHeaderPrompt(m.headerIndex)
		} else {
			m.body.Focus()
		}
	}
}

func (m *model) stopEditing() {
	m.urlInput.Blur()
	m.body.Blur()
}

func (m *model) moveFocus(reverse bool) {
	m.stopEditing()
	if reverse {
		m.focus = (m.focus - 1 + 4) % 4
	} else {
		m.focus = (m.focus + 1) % 4
	}
	m.autosaveSelectedRequest()
}

func (m *model) moveSelection(delta int) {
	switch m.focus {
	case focusSidebar:
		rows := m.sidebarRows()
		if len(rows) == 0 {
			return
		}
		m.selectedRow = clamp(m.selectedRow+delta, 0, len(rows)-1)
	case focusRequestTab:
		if m.activeTab == tabHeaders && len(m.headerRows) > 0 {
			m.headerIndex = clamp(m.headerIndex+delta, 0, len(m.headerRows)-1)
			m.autosaveSelectedRequest()
		}
	case focusResponse:
		if delta > 0 {
			m.response.LineDown(delta)
		} else {
			m.response.LineUp(-delta)
		}
	}
}

func (m *model) jumpTop() {
	if m.focus == focusResponse {
		m.response.GotoTop()
		return
	}
	if m.focus == focusSidebar {
		m.selectedRow = 0
	} else if m.focus == focusRequestTab && m.activeTab == tabHeaders {
		m.headerIndex = 0
		m.autosaveSelectedRequest()
	}
}

func (m *model) jumpBottom() {
	if m.focus == focusResponse {
		m.response.GotoBottom()
		return
	}
	if m.focus == focusSidebar {
		m.selectedRow = max(0, len(m.sidebarRows())-1)
	} else if m.focus == focusRequestTab && m.activeTab == tabHeaders {
		m.headerIndex = max(0, len(m.headerRows)-1)
		m.autosaveSelectedRequest()
	}
}

func (m *model) toggleTab() {
	if m.focus == focusResponse {
		m.selectResponseTab(m.responseTab != responseHeaders)
		m.updateResponseViewport()
		return
	}
	m.selectRequestTab(m.activeTab != tabBody)
	if m.focus != focusResponse && m.focus != focusSidebar {
		m.focus = focusRequestTab
	}
}

func (m *model) selectHeadersTab() {
	if m.focus == focusResponse {
		m.selectResponseTab(true)
		return
	}
	m.selectRequestTab(true)
}

func (m *model) selectBodyTab() {
	if m.focus == focusResponse {
		m.selectResponseTab(false)
		return
	}
	m.selectRequestTab(false)
}

func (m *model) selectRequestTab(headers bool) {
	if headers {
		m.activeTab = tabHeaders
	} else {
		m.activeTab = tabBody
	}
	if m.focus != focusSidebar && m.focus != focusResponse {
		m.focus = focusRequestTab
	}
	m.autosaveSelectedRequest()
}

func (m *model) selectResponseTab(headers bool) {
	if headers {
		m.responseTab = responseHeaders
	} else {
		m.responseTab = responseBody
	}
	m.updateResponseViewport()
}

func (m *model) updateResponseViewport() {
	content := mutedStyle.Render("Response will appear here. Press s to send.")
	if m.respStatus != "" {
		if m.responseTab == responseHeaders {
			content = m.respStatus + "\n\n" + m.respHeaders
		} else {
			content = m.respStatus + "\n\n" + m.respBody
		}
	}
	m.response.SetContent(content)
}

func (m *model) openPrompt(mode promptMode) {
	m.stopEditing()
	m.promptMode = mode
	m.promptInput.Reset()
	m.promptInput.SetValue("")
	m.promptInput.Focus()
	m.promptValue.Blur()
}

func (m *model) openHeaderPrompt(index int) {
	m.stopEditing()
	m.promptMode = promptHeader
	m.editHeader = index
	m.promptInput.Reset()
	m.promptValue.Reset()
	m.promptInput.Placeholder = "Header name"
	m.promptValue.Placeholder = "Header value"
	if index >= 0 && index < len(m.headerRows) {
		m.promptInput.SetValue(m.headerRows[index].Key)
		m.promptValue.SetValue(m.headerRows[index].Value)
	}
	m.promptInput.Focus()
	m.promptValue.Blur()
}

func (m *model) openHistoryPrompt() {
	if len(m.history) == 0 {
		m.message = mutedStyle.Render("No sent requests yet")
		return
	}
	m.stopEditing()
	m.promptMode = promptHistory
	m.historyIndex = clamp(m.historyIndex, 0, len(m.history)-1)
	m.promptInput.Blur()
	m.promptValue.Blur()
}

func (m *model) moveHistorySelection(delta int) {
	if len(m.history) == 0 {
		return
	}
	m.historyIndex = clamp(m.historyIndex+delta, 0, len(m.history)-1)
}

func (m *model) restoreHistoryRequest() {
	if len(m.history) == 0 || m.historyIndex >= len(m.history) {
		m.closePrompt()
		return
	}
	item := m.history[m.historyIndex]
	m.applyRequestSnapshot(item.Request)
	m.respStatus = ""
	m.respBody = ""
	m.respHeaders = ""
	m.responseTab = responseBody
	m.updateResponseViewport()
	m.autosaveSelectedRequest()
	m.message = successStyle.Render("Restored " + item.Request.Method + " " + item.Request.URL)
	m.closePrompt()
}

func (m *model) toggleHeaderPromptField() {
	if m.promptInput.Focused() {
		m.promptInput.Blur()
		m.promptValue.Focus()
		return
	}
	m.promptValue.Blur()
	m.promptInput.Focus()
}

func (m *model) openRenamePrompt() {
	rows := m.sidebarRows()
	if len(rows) == 0 || m.selectedRow >= len(rows) {
		return
	}
	row := rows[m.selectedRow]
	m.stopEditing()
	m.promptInput.Reset()
	if row.isRequest {
		m.promptMode = promptRenameRequest
		m.promptInput.SetValue(m.collections[row.collection].Requests[row.request].Name)
	} else {
		m.promptMode = promptRenameCollection
		m.promptInput.SetValue(m.collections[row.collection].Name)
	}
	m.promptInput.Focus()
}

func (m *model) openDeletePrompt() {
	rows := m.sidebarRows()
	if len(rows) == 0 || m.selectedRow >= len(rows) {
		return
	}
	m.stopEditing()
	if rows[m.selectedRow].isRequest {
		m.promptMode = promptDeleteRequest
	} else {
		m.promptMode = promptDeleteCollection
	}
}

func (m *model) closePrompt() {
	m.promptInput.Blur()
	m.promptValue.Blur()
	m.promptInput.Reset()
	m.promptValue.Reset()
	m.promptMode = promptNone
	m.editHeader = -1
}

func (m *model) confirmPrompt() {
	if m.promptMode.isDelete() {
		switch m.promptMode {
		case promptDeleteCollection:
			m.deleteSelectedCollection()
		case promptDeleteRequest:
			m.deleteSelectedRequest()
		}
		m.closePrompt()
		return
	}

	switch m.promptMode {
	case promptHeader:
		m.confirmHeaderPrompt()
		return
	}

	name := strings.TrimSpace(m.promptInput.Value())
	if name == "" {
		m.message = errorStyle.Render("Name is required")
		return
	}
	switch m.promptMode {
	case promptCollection:
		m.createCollection(name)
	case promptRequest:
		m.newRequestInSelectedCollection(name)
	case promptRenameCollection:
		m.renameSelectedCollection(name)
	case promptRenameRequest:
		m.renameSelectedRequest(name)
	case promptBearer:
		m.setBearerToken(name)
	}
	m.closePrompt()
}

func (m *model) confirmHeaderPrompt() {
	key := strings.TrimSpace(m.promptInput.Value())
	value := strings.TrimSpace(m.promptValue.Value())
	if key == "" {
		m.message = errorStyle.Render("Header key is required")
		return
	}
	header := headerPair{Key: key, Value: value}
	if m.editHeader >= 0 && m.editHeader < len(m.headerRows) {
		m.headerRows[m.editHeader] = header
		m.headerIndex = m.editHeader
	} else {
		m.headerRows = append(m.headerRows, header)
		m.headerIndex = len(m.headerRows) - 1
	}
	m.message = successStyle.Render("Updated header")
	m.autosaveSelectedRequest()
	m.closePrompt()
}

func (m *model) setBearerToken(token string) {
	m.setHeader("Authorization", "Bearer "+token)
	m.message = successStyle.Render("Updated bearer auth")
	m.autosaveSelectedRequest()
}

func (m *model) setHeader(key, value string) {
	for i, header := range m.headerRows {
		if strings.EqualFold(header.Key, key) {
			m.headerRows[i] = headerPair{Key: key, Value: value}
			m.headerIndex = i
			return
		}
	}
	m.headerRows = append(m.headerRows, headerPair{Key: key, Value: value})
	m.headerIndex = len(m.headerRows) - 1
}

func (m *model) deleteSelectedHeader() {
	if len(m.headerRows) == 0 || m.headerIndex >= len(m.headerRows) {
		return
	}
	m.headerRows = append(m.headerRows[:m.headerIndex], m.headerRows[m.headerIndex+1:]...)
	m.headerIndex = clamp(m.headerIndex, 0, max(0, len(m.headerRows)-1))
	m.message = successStyle.Render("Deleted header")
	m.autosaveSelectedRequest()
}

func (m *model) createCollection(name string) {
	m.collections = append(m.collections, collection{Name: name})
	m.selectedRow = len(m.sidebarRows()) - 1
	m.focus = focusSidebar
	if err := m.persistState(); err != nil {
		m.message = errorStyle.Render(err.Error())
		return
	}
	m.message = successStyle.Render("Created " + name)
}

func (m *model) newRequestInSelectedCollection(name string) {
	if len(m.collections) == 0 {
		m.collections = append(m.collections, collection{Name: "Collection 1"})
		m.selectedRow = 0
	}
	collectionIndex := m.selectedCollection()
	if collectionIndex < 0 || collectionIndex >= len(m.collections) {
		collectionIndex = 0
	}
	req := savedRequest{
		Name:    name,
		Method:  methods[m.methodIndex],
		Headers: "Content-Type: application/json",
	}
	m.collections[collectionIndex].Requests = append(m.collections[collectionIndex].Requests, req)
	m.selectRequest(collectionIndex, len(m.collections[collectionIndex].Requests)-1)
	m.loadSelectedRequest()
	m.focus = focusURL
	m.autosaveSelectedRequest()
	m.message = successStyle.Render("Created " + req.Name)
}

func (m *model) renameSelectedCollection(name string) {
	rows := m.sidebarRows()
	if len(rows) == 0 || m.selectedRow >= len(rows) {
		return
	}
	row := rows[m.selectedRow]
	m.collections[row.collection].Name = name
	if err := m.persistState(); err != nil {
		m.message = errorStyle.Render(err.Error())
		return
	}
	m.message = successStyle.Render("Renamed collection")
}

func (m *model) renameSelectedRequest(name string) {
	rows := m.sidebarRows()
	if len(rows) == 0 || m.selectedRow >= len(rows) {
		return
	}
	row := rows[m.selectedRow]
	if !row.isRequest {
		m.renameSelectedCollection(name)
		return
	}
	m.collections[row.collection].Requests[row.request].Name = name
	m.nameInput.SetValue(name)
	if err := m.persistState(); err != nil {
		m.message = errorStyle.Render(err.Error())
		return
	}
	m.message = successStyle.Render("Renamed request")
}

func (m *model) deleteSelectedCollection() {
	rows := m.sidebarRows()
	if len(rows) == 0 || m.selectedRow >= len(rows) {
		return
	}
	row := rows[m.selectedRow]
	name := m.collections[row.collection].Name
	m.collections = append(m.collections[:row.collection], m.collections[row.collection+1:]...)
	m.selectedRow = clamp(m.selectedRow, 0, max(0, len(m.sidebarRows())-1))
	if err := m.persistState(); err != nil {
		m.message = errorStyle.Render(err.Error())
		return
	}
	m.message = successStyle.Render("Deleted " + name)
}

func (m *model) deleteSelectedRequest() {
	rows := m.sidebarRows()
	if len(rows) == 0 || m.selectedRow >= len(rows) {
		return
	}
	row := rows[m.selectedRow]
	if !row.isRequest {
		m.deleteSelectedCollection()
		return
	}
	name := m.collections[row.collection].Requests[row.request].Name
	requests := m.collections[row.collection].Requests
	m.collections[row.collection].Requests = append(requests[:row.request], requests[row.request+1:]...)
	m.selectedRow = clamp(m.selectedRow, 0, max(0, len(m.sidebarRows())-1))
	if err := m.persistState(); err != nil {
		m.message = errorStyle.Render(err.Error())
		return
	}
	m.message = successStyle.Render("Deleted " + name)
}

func loadAppState() (appState, error) {
	path, err := configPath()
	if err != nil {
		return appState{LastCollection: -1, LastRequest: -1}, err
	}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return appState{LastCollection: -1, LastRequest: -1}, nil
	}
	if err != nil {
		return appState{LastCollection: -1, LastRequest: -1}, fmt.Errorf("could not read collections: %w", err)
	}

	var state appState
	if err := json.Unmarshal(data, &state); err == nil && bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) {
		state.History = trimHistory(state.History)
		return state, nil
	}

	var collections []collection
	if err := json.Unmarshal(data, &collections); err != nil {
		return appState{LastCollection: -1, LastRequest: -1}, fmt.Errorf("could not parse collections: %w", err)
	}
	return appState{Collections: collections, LastCollection: -1, LastRequest: -1}, nil
}

func saveCollections(collections []collection) error {
	state, _ := loadAppState()
	state.Collections = collections
	return saveAppState(state)
}

func trimHistory(history []requestHistory) []requestHistory {
	if len(history) > 10 {
		return history[:10]
	}
	return history
}

func saveAppState(state appState) error {
	path, err := configPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("could not create config directory: %w", err)
	}
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return fmt.Errorf("could not encode collections: %w", err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return fmt.Errorf("could not save collections: %w", err)
	}
	return nil
}

func configPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("could not locate config directory: %w", err)
	}
	return filepath.Join(dir, "art", collectionsFile), nil
}

func (m *model) loadSelectedRequest() {
	rows := m.sidebarRows()
	if len(rows) == 0 || m.selectedRow >= len(rows) {
		return
	}
	row := rows[m.selectedRow]
	if !row.isRequest {
		m.focus = focusSidebar
		return
	}
	req := m.collections[row.collection].Requests[row.request]
	m.applyRequestSnapshot(req)
	m.lastCollection = row.collection
	m.lastRequest = row.request
	_ = m.persistState()
}

func (m *model) applyRequestSnapshot(req savedRequest) {
	m.nameInput.SetValue(req.Name)
	m.methodIndex = indexMethod(req.Method)
	m.urlInput.SetValue(req.URL)
	m.headerRows = parseHeaderRows(req.Headers)
	m.headerIndex = 0
	m.body.SetValue(req.Body)
	m.applySavedView(req.View)
}

func (m model) currentRequest() savedRequest {
	return savedRequest{
		Name:    strings.TrimSpace(m.nameInput.Value()),
		Method:  methods[m.methodIndex],
		URL:     strings.TrimSpace(m.urlInput.Value()),
		Headers: formatHeaderRows(m.headerRows),
		Body:    m.body.Value(),
		View:    m.currentViewName(),
	}
}

func (m *model) restoreLastRequest() {
	if m.lastCollection < 0 || m.lastRequest < 0 || m.lastCollection >= len(m.collections) || m.lastRequest >= len(m.collections[m.lastCollection].Requests) {
		m.focus = focusSidebar
		return
	}
	m.selectRequest(m.lastCollection, m.lastRequest)
	m.loadSelectedRequest()
}

func (m *model) autosaveSelectedRequest() {
	row, ok := m.selectedRequestRow()
	if !ok {
		return
	}
	m.collections[row.collection].Requests[row.request] = m.currentRequest()
	m.lastCollection = row.collection
	m.lastRequest = row.request
	if err := m.persistState(); err != nil {
		m.message = errorStyle.Render(err.Error())
	}
}

func (m model) selectedRequestRow() (sidebarRow, bool) {
	rows := m.sidebarRows()
	if len(rows) == 0 || m.selectedRow >= len(rows) || !rows[m.selectedRow].isRequest {
		return sidebarRow{}, false
	}
	return rows[m.selectedRow], true
}

func (m model) persistState() error {
	return saveAppState(appState{Collections: m.collections, LastCollection: m.lastCollection, LastRequest: m.lastRequest, History: trimHistory(m.history)})
}

func (m *model) addHistory(msg responseMsg) {
	m.history = append([]requestHistory{{
		Request:  msg.request,
		Status:   msg.status,
		Duration: msg.duration,
		Size:     msg.size,
		SentAt:   time.Now(),
	}}, m.history...)
	m.history = trimHistory(m.history)
	m.historyIndex = 0
	if err := m.persistState(); err != nil {
		m.message = errorStyle.Render(err.Error())
	}
}

func (m model) currentViewName() string {
	switch m.focus {
	case focusURL:
		return "url"
	case focusRequestTab:
		if m.activeTab == tabHeaders {
			return "headers"
		}
		return "body"
	case focusResponse:
		if m.responseTab == responseHeaders {
			return "responseHeaders"
		}
		return "responseBody"
	default:
		return "collections"
	}
}

func (m *model) applySavedView(view string) {
	switch view {
	case "headers":
		m.activeTab = tabHeaders
		m.focus = focusRequestTab
	case "body":
		m.activeTab = tabBody
		m.focus = focusRequestTab
	case "responseHeaders":
		m.responseTab = responseHeaders
		m.focus = focusResponse
	case "responseBody":
		m.responseTab = responseBody
		m.focus = focusResponse
	case "collections":
		m.focus = focusSidebar
	default:
		m.focus = focusURL
	}
}

func (m model) selectedCollection() int {
	rows := m.sidebarRows()
	if len(rows) == 0 || m.selectedRow >= len(rows) {
		return 0
	}
	return rows[m.selectedRow].collection
}

func (m *model) selectRequest(collectionIndex, requestIndex int) {
	for i, row := range m.sidebarRows() {
		if row.isRequest && row.collection == collectionIndex && row.request == requestIndex {
			m.selectedRow = i
			return
		}
	}
}

func (m model) sidebarRows() []sidebarRow {
	rows := make([]sidebarRow, 0)
	for collectionIndex, collection := range m.collections {
		rows = append(rows, sidebarRow{collection: collectionIndex, request: -1})
		for requestIndex := range collection.Requests {
			rows = append(rows, sidebarRow{collection: collectionIndex, request: requestIndex, isRequest: true})
		}
	}
	return rows
}

func (m model) sendRequest() tea.Cmd {
	req := m.currentRequest()
	if req.URL == "" {
		return func() tea.Msg { return responseMsg{err: fmt.Errorf("URL is required")} }
	}

	headers, err := parseHeaders(req.Headers)
	if err != nil {
		return func() tea.Msg { return responseMsg{err: err} }
	}

	return func() tea.Msg {
		return doRequest(req, headers)
	}
}

func doRequest(request savedRequest, headers http.Header) responseMsg {
	ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
	defer cancel()

	var reader io.Reader
	if strings.TrimSpace(request.Body) != "" && allowsBody(request.Method) {
		reader = strings.NewReader(request.Body)
	}

	req, err := http.NewRequestWithContext(ctx, request.Method, request.URL, reader)
	if err != nil {
		return responseMsg{err: err}
	}
	req.Header = headers.Clone()

	started := time.Now()
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return responseMsg{err: err}
	}
	defer res.Body.Close()

	data, err := io.ReadAll(res.Body)
	if err != nil {
		return responseMsg{err: err}
	}

	return responseMsg{
		request:  request,
		status:   res.Status,
		headers:  res.Header,
		body:     prettyBody(data, res.Header.Get("Content-Type")),
		size:     len(data),
		duration: time.Since(started),
	}
}

func formatBytes(size int) string {
	const unit = 1024
	if size < unit {
		return fmt.Sprintf("%d B", size)
	}
	value := float64(size)
	for _, suffix := range []string{"KB", "MB", "GB"} {
		value /= unit
		if value < unit {
			return fmt.Sprintf("%.1f %s", value, suffix)
		}
	}
	return fmt.Sprintf("%.1f TB", value/unit)
}

func parseHeaders(raw string) (http.Header, error) {
	headers := http.Header{}
	for i, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok || strings.TrimSpace(key) == "" {
			return nil, fmt.Errorf("invalid header on line %d: use Key: Value", i+1)
		}
		headers.Add(strings.TrimSpace(key), strings.TrimSpace(value))
	}
	return headers, nil
}

func parseHeaderRows(raw string) []headerPair {
	rows := make([]headerPair, 0)
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok || strings.TrimSpace(key) == "" {
			continue
		}
		rows = append(rows, headerPair{Key: strings.TrimSpace(key), Value: strings.TrimSpace(value)})
	}
	return rows
}

func formatHeaderRows(rows []headerPair) string {
	lines := make([]string, 0, len(rows))
	for _, row := range rows {
		key := strings.TrimSpace(row.Key)
		if key == "" {
			continue
		}
		lines = append(lines, key+": "+strings.TrimSpace(row.Value))
	}
	return strings.Join(lines, "\n")
}

func prettyBody(data []byte, contentType string) string {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return mutedStyle.Render("<empty body>")
	}
	if strings.Contains(strings.ToLower(contentType), "json") || json.Valid(trimmed) {
		var out bytes.Buffer
		if err := json.Indent(&out, trimmed, "", "  "); err == nil {
			return colorizeJSON(out.String())
		}
	}
	return string(data)
}

func formatHeaders(headers http.Header) string {
	var b strings.Builder
	keys := make([]string, 0, len(headers))
	for key := range headers {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		fmt.Fprintf(&b, "%s: %s\n", key, strings.Join(headers.Values(key), ", "))
	}
	return b.String()
}

func colorizeJSON(raw string) string {
	return colorizeJSONAt(raw, -1)
}

func colorizeJSONWithCursor(raw string, cursorOffset int) string {
	return colorizeJSONAt(raw, cursorOffset)
}

func colorizeJSONAt(raw string, cursorOffset int) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		if cursorOffset >= 0 {
			return cursorStyle.Render(" ")
		}
		return mutedStyle.Render("<empty body>")
	}
	if !json.Valid([]byte(trimmed)) {
		if cursorOffset >= 0 {
			return renderCursorInPlainText(raw, cursorOffset)
		}
		return raw
	}

	var b strings.Builder
	for i := 0; i < len(raw); {
		ch := raw[i]
		switch {
		case ch == '"':
			end := i + 1
			escaped := false
			for end < len(raw) {
				if raw[end] == '\\' && !escaped {
					escaped = true
					end++
					continue
				}
				if raw[end] == '"' && !escaped {
					end++
					break
				}
				escaped = false
				end++
			}
			token := raw[i:end]
			j := end
			for j < len(raw) && (raw[j] == ' ' || raw[j] == '\t' || raw[j] == '\r' || raw[j] == '\n') {
				j++
			}
			if j < len(raw) && raw[j] == ':' {
				b.WriteString(renderStyledToken(token, i, cursorOffset, jsonKeyStyle))
			} else {
				b.WriteString(renderStyledToken(token, i, cursorOffset, jsonStrStyle))
			}
			i = end
		case strings.HasPrefix(raw[i:], "true"):
			b.WriteString(renderStyledToken("true", i, cursorOffset, jsonBoolStyle))
			i += 4
		case strings.HasPrefix(raw[i:], "false"):
			b.WriteString(renderStyledToken("false", i, cursorOffset, jsonBoolStyle))
			i += 5
		case strings.HasPrefix(raw[i:], "null"):
			b.WriteString(renderStyledToken("null", i, cursorOffset, jsonNullStyle))
			i += 4
		case ch == '-' || (ch >= '0' && ch <= '9'):
			end := i + 1
			for end < len(raw) && strings.ContainsRune("0123456789.eE+-", rune(raw[end])) {
				end++
			}
			b.WriteString(renderStyledToken(raw[i:end], i, cursorOffset, jsonNumStyle))
			i = end
		case strings.ContainsRune("{}[]:,", rune(ch)):
			b.WriteString(renderStyledToken(string(ch), i, cursorOffset, jsonPuncStyle))
			i++
		default:
			if i == cursorOffset {
				b.WriteString(cursorStyle.Render(string(ch)))
			} else {
				b.WriteByte(ch)
			}
			i++
		}
	}
	if cursorOffset == len(raw) {
		b.WriteString(cursorStyle.Render(" "))
	}
	return b.String()
}

func renderStyledToken(token string, start int, cursorOffset int, style lipgloss.Style) string {
	if cursorOffset < start || cursorOffset >= start+len(token) {
		return style.Render(token)
	}
	rel := cursorOffset - start
	return style.Render(token[:rel]) + cursorStyle.Render(token[rel:rel+1]) + style.Render(token[rel+1:])
}

func renderCursorInPlainText(raw string, cursorOffset int) string {
	cursorOffset = clamp(cursorOffset, 0, len(raw))
	if cursorOffset == len(raw) {
		return raw + cursorStyle.Render(" ")
	}
	return raw[:cursorOffset] + cursorStyle.Render(raw[cursorOffset:cursorOffset+1]) + raw[cursorOffset+1:]
}

func allowsBody(method string) bool {
	switch method {
	case "POST", "PUT", "PATCH", "DELETE":
		return true
	default:
		return false
	}
}

func indexMethod(method string) int {
	for i, candidate := range methods {
		if candidate == method {
			return i
		}
	}
	return 0
}

func truncate(s string, width int) string {
	if width <= 0 || len(s) <= width {
		return s
	}
	if width <= 3 {
		return strings.Repeat(".", width)
	}
	return s[:width-3] + "..."
}

func truncateDisplay(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if lipgloss.Width(s) > width {
		s = lipgloss.NewStyle().Inline(true).MaxWidth(width).Render(s)
	}
	return s + strings.Repeat(" ", max(0, width-lipgloss.Width(s)))
}

func clamp(v, low, high int) int {
	if v < low {
		return low
	}
	if v > high {
		return high
	}
	return v
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func main() {
	program := tea.NewProgram(initialModel(), tea.WithAltScreen())
	if _, err := program.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "art: %v\n", err)
		os.Exit(1)
	}
}
