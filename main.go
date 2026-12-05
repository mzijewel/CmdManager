package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/atotto/clipboard"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

const (
	dataFileName   = "data.json"
	configFileName = "config.json"
)

// Global colors
var (
	colorBorder   = tcell.ColorDarkCyan
	colorTitle    = tcell.ColorDarkCyan
	colorSelected = tcell.ColorDarkCyan
	colorNormal   = tcell.ColorWhite
	colorHelp     = tcell.ColorBlue
	colorError    = tcell.ColorRed
	colorSuccess  = tcell.ColorGreen
	colorStatusBg = tcell.ColorPurple
	colorStatusFg = tcell.ColorBlack
	colorWhite    = tcell.ColorWhite
	colorContent  = tcell.ColorReset // terminal default foreground (works in light & dark)
)

var (
	jsonFilePath     string
	configFilePath   string
	app              *tview.Application
	appScreen        tcell.Screen
	mainFlex         *tview.Flex
	commandList      *tview.List
	detailsText      *tview.TextView
	statusBar        *tview.TextView
	items            []Item
	filteredItems    []Item
	selectedIndex    int
	selectedItemKeys map[string]bool
	rebuildingList   bool
	filterText       string
	currentMode      string
	message          string
	messageTimer     *time.Timer
	tempDataPath     string
	addForm          *tview.Flex
	editForm         *tview.Flex
	changePathFlex   *tview.Flex
	helpModal        *tview.Flex
	deleteModal      *tview.Flex
	searchInput      *tview.Flex
	mainPages        *tview.Pages
)

// Item represents a command item
type Item struct {
	Cmd  string `json:"cmd"`
	Desc string `json:"desc"`
}

// itemKey returns a unique key for an item based on its command and description
func itemKey(item Item) string {
	return item.Cmd + "\x00" + item.Desc
}

// Config represents the application configuration
type Config struct {
	DataPath string `json:"dataPath"`
}

func init() {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		homeDir = "."
	}
	configDir := filepath.Join(homeDir, ".cmdmanager")
	configFilePath = filepath.Join(configDir, configFileName)

	// Default data path
	jsonFilePath = filepath.Join(".", ".data.json")

	// Load config and override data path if set
	config, err := loadConfig()
	if err == nil && config.DataPath != "" {
		jsonFilePath = config.DataPath
	}

	// Initialize selection map
	selectedItemKeys = make(map[string]bool)
}

// clearSelection removes all selected items
func clearSelection() {
	selectedItemKeys = make(map[string]bool)
}

// loadConfig loads configuration from config file
func loadConfig() (*Config, error) {
	data, err := os.ReadFile(configFilePath)
	if err != nil {
		if os.IsNotExist(err) {
			return &Config{DataPath: ""}, nil
		}
		return nil, err
	}

	var config Config
	if err := json.Unmarshal(data, &config); err != nil {
		return nil, err
	}

	return &config, nil
}

// saveConfig saves configuration to config file
func saveConfig(config *Config) error {
	dir := filepath.Dir(configFilePath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	var buf strings.Builder
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "    ")
	if err := encoder.Encode(config); err != nil {
		return err
	}

	return os.WriteFile(configFilePath, []byte(buf.String()), 0o644)
}

// loadItems loads items from the JSON file
func loadItems() ([]Item, error) {
	data, err := os.ReadFile(jsonFilePath)
	if err != nil {
		if os.IsNotExist(err) {
			return []Item{}, nil
		}
		return nil, err
	}

	var items []Item
	if err := json.Unmarshal(data, &items); err != nil {
		return nil, err
	}

	// Sort items by Cmd in ascending order
	sort.Slice(items, func(i, j int) bool {
		return items[i].Cmd < items[j].Cmd
	})

	return items, nil
}

// saveItems saves items to the JSON file
func saveItems(items []Item) error {
	dir := filepath.Dir(jsonFilePath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	var buf strings.Builder
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "    ")
	if err := encoder.Encode(items); err != nil {
		return err
	}

	return os.WriteFile(jsonFilePath, []byte(buf.String()), 0o644)
}

// updateList updates the command list with current items and filter
func updateList(clearSel bool) {

	rebuildingList = true
	defer func() { rebuildingList = false }()
	commandList.Clear()
	filteredItems = []Item{}
	if clearSel {
		clearSelection() // Clear selection when list is rebuilt (e.g., filter changed)
	}

	filteredIdx := 0
	for _, item := range items {
		if filterText == "" || strings.Contains(item.Cmd, filterText) || strings.Contains(item.Desc, filterText) {
			var display string
			if selectedItemKeys[itemKey(item)] {
				display = fmt.Sprintf("[green][✓] [-]%s", item.Cmd)
			} else {
				display = fmt.Sprintf("[gray][%d] [-]%s", filteredIdx+1, item.Cmd)
			}
			commandList.AddItem(display, "", 0, nil)
			filteredItems = append(filteredItems, item)
			filteredIdx++
		}
	}

	// Update list title with item count and selected count
	total := len(items)
	filtered := len(filteredItems)
	selected := len(selectedItemKeys)
	title := fmt.Sprintf(" Commands [%d/%d] ", filtered, total)
	if selected > 0 {
		title = fmt.Sprintf(" Commands [%d/%d] (Selected: %d) ", filtered, total, selected)
	}
	commandList.SetTitle(title)
	commandList.SetTitleColor(colorTitle)

	// Reset selected index if out of bounds
	if selectedIndex >= len(filteredItems) {

		selectedIndex = len(filteredItems) - 1
	}
	if selectedIndex < 0 && len(filteredItems) > 0 {

		selectedIndex = 0
	}
	// Restore cursor position
	if len(filteredItems) > 0 && selectedIndex >= 0 {

		commandList.SetCurrentItem(selectedIndex)
	}

	updateStatusBar()
	updateDetails()
}

// updateStatusBar updates the status bar text
func updateStatusBar() {
	selectedCount := len(selectedItemKeys)
	prefix := ""
	if selectedCount > 0 {
		prefix = fmt.Sprintf(" [%s]Selected: %d[-] |", colorSuccess.String(), selectedCount)
	}
	statusBar.SetText(fmt.Sprintf("%s [%s]<Space> Select   <u> Clear   <c> Copy   <a> Add   <e> Edit   <d> Delete   <p> Path   </> Search   <?> Help   <q> Quit ", prefix, colorHelp.String()))
}

// updateDetails updates the details panel with selected item
func updateDetails() {
	if len(filteredItems) == 0 {
		detailsText.SetText("")
		return
	}

	if selectedIndex >= 0 && selectedIndex < len(filteredItems) {
		item := filteredItems[selectedIndex]
		detailsText.SetText(item.Desc)
	} else {
		detailsText.SetText("")
	}
}

// showMessage displays a temporary message in the status bar
func showMessage(msg string) {
	message = msg
	statusBar.SetText(fmt.Sprintf("[%s] %s [-]", colorSuccess.String(), msg))

	if messageTimer != nil {
		messageTimer.Stop()
	}

	messageTimer = time.AfterFunc(3*time.Second, func() {
		app.QueueUpdateDraw(func() {
			updateStatusBar()
		})
	})
}

// createMainFlex creates the main flex layout
func createMainFlex() *tview.Flex {
	commandList = tview.NewList().
		ShowSecondaryText(false).
		SetHighlightFullLine(true).
		SetSelectedBackgroundColor(colorSelected)

	commandList.SetBorder(true).
		SetTitle(" Commands ").
		SetTitleColor(colorTitle)

	commandList.SetChangedFunc(func(index int, mainText string, secondaryText string, shortcut rune) {

		if rebuildingList {
			return
		}
		selectedIndex = index
		updateDetails()
	})

	commandList.SetSelectedFunc(func(index int, mainText string, secondaryText string, shortcut rune) {
		copyToClipboard()
	})

	detailsText = tview.NewTextView().
		SetDynamicColors(true).
		SetWordWrap(true)

	detailsText.SetBorder(true).
		SetTitle(" Details ").
		SetTitleColor(colorTitle)

	statusBar = tview.NewTextView().
		SetDynamicColors(true).
		SetTextAlign(tview.AlignCenter)

	// First row: 2 columns (list and details)
	firstRow := tview.NewFlex().SetDirection(tview.FlexColumn).
		AddItem(commandList, 0, 1, true).
		AddItem(detailsText, 0, 1, false)

	// Second row: status bar (full width)
	secondRow := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(statusBar, 1, 0, false)

	mainFlex = tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(firstRow, 0, 1, true).
		AddItem(secondRow, 1, 0, false)

	return mainFlex
}

// createFormOverlay creates a centered overlay for forms
func createFormOverlay(content tview.Primitive, width, height int) *tview.Flex {
	overlay := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(nil, 0, 1, false).
		AddItem(tview.NewFlex().SetDirection(tview.FlexColumn).
			AddItem(nil, 0, 1, false).
			AddItem(tview.NewFlex().SetDirection(tview.FlexRow).
				AddItem(nil, 0, 1, false).
				AddItem(content, height, 0, true).
				AddItem(nil, 0, 1, false), width, 0, true).
			AddItem(nil, 0, 1, false), 0, 1, false).
		AddItem(nil, 0, 1, false)

	return overlay
}

// EntryFormMode represents the mode of the entry form
type EntryFormMode int

const (
	ModeAdd EntryFormMode = iota
	ModeEdit
)

// EntryFormConfig holds configuration for the entry form
type EntryFormConfig struct {
	Mode          EntryFormMode
	Title         string
	PageName      string
	InitialCmd    string
	InitialDesc   string
	OriginalIndex int // For edit mode, the index in items slice
	FilteredIndex int // For edit mode, the index in filteredItems slice
	OnSave        func(cmd, desc string)
	OnCancel      func()
}

// createEntryForm creates a reusable form for adding or editing commands
func createEntryForm(config EntryFormConfig) *tview.Flex {
	cmdInput := tview.NewInputField().
		SetFieldBackgroundColor(tcell.ColorReset)

	cmdInput.SetBorder(true).
		SetTitle(fmt.Sprintf(" Command ----- [%s]<Enter> Next ", colorHelp.String())).
		SetTitleColor(colorTitle).
		SetTitleAlign(tview.AlignLeft)

	cmdInput.SetText(config.InitialCmd).SetFieldTextColor(colorContent)

	// Description text view for multiline input
	descText := tview.NewTextArea()
	descText.SetText(config.InitialDesc, true)
	descText.SetTextStyle(tcell.StyleDefault.Foreground(colorContent))

	descText.SetBorder(true).
		SetTitle(fmt.Sprintf(" Description ----- [%s]<Ctrl+S> Save, <Esc> Cancel ", colorHelp.String())).
		SetTitleColor(colorTitle).
		SetTitleAlign(tview.AlignLeft)

	// Container for input fields
	formContent := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(cmdInput, 3, 0, false).
		AddItem(descText, 0, 1, true)

	formContent.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyEsc {
			mainPages.RemovePage(config.PageName)
			if config.OnCancel != nil {
				config.OnCancel()
			}
			app.SetFocus(commandList)
			return nil
		}

		// Ctrl+S to save
		if event.Key() == tcell.KeyCtrlS {
			cmd := cmdInput.GetText()
			desc := descText.GetText()

			if cmd == "" {
				return nil
			}

			if config.OnSave != nil {
				config.OnSave(cmd, desc)
			}

			mainPages.RemovePage(config.PageName)
			app.SetFocus(commandList)
			return nil
		}

		// Enter on command field moves to description
		if event.Key() == tcell.KeyEnter {
			if cmdInput.HasFocus() {
				cmd := cmdInput.GetText()
				if cmd != "" {
					app.SetFocus(descText)
				}
				return nil
			}
		}

		// Tab to switch between fields
		if event.Key() == tcell.KeyTab {
			if cmdInput.HasFocus() {
				cmd := cmdInput.GetText()
				if cmd != "" {
					app.SetFocus(descText)
				}
			} else if descText.HasFocus() {
				app.SetFocus(cmdInput)
			}
			return nil
		}

		// Shift+Tab to go back
		if event.Key() == tcell.KeyBacktab {
			if descText.HasFocus() {
				app.SetFocus(cmdInput)
			}
			return nil
		}

		return event
	})

	return createFormOverlay(formContent, 60, 15)
}

// createChangePathOverlay creates the overlay for changing data path
func createChangePathOverlay() *tview.Flex {
	// Path input field with border and title
	pathInput := tview.NewInputField().
		SetFieldBackgroundColor(tcell.ColorReset).
		SetText(jsonFilePath).SetFieldTextColor(colorContent)

	pathInput.SetBorder(true).
		SetTitle(fmt.Sprintf(" New Path ----- [%s]<Enter> save) ", colorHelp.String())).
		SetTitleColor(colorTitle).
		SetTitleAlign(tview.AlignLeft)

	pathInput.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyEsc {
			mainPages.RemovePage("changepath")
			app.SetFocus(commandList)
			return nil
		}

		if event.Key() == tcell.KeyEnter {
			newPath := pathInput.GetText()

			if newPath == "" {
				showMessage("Path change cancelled")
				mainPages.RemovePage("changepath")
				app.SetFocus(commandList)
				return nil
			}

			config := &Config{DataPath: newPath}
			if err := saveConfig(config); err != nil {
				showMessage("Error saving config: " + err.Error())
			} else {
				jsonFilePath = newPath

				// Reload items
				loadedItems, err := loadItems()
				if err != nil {
					showMessage("Error loading from new path: " + err.Error())
				} else {
					items = loadedItems
					selectedIndex = 0
					updateList(true)
					showMessage("Data path changed to: " + newPath)
				}
			}

			mainPages.RemovePage("changepath")
			app.SetFocus(commandList)
			return nil
		}

		return event
	})

	overlay := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(nil, 0, 1, false).
		AddItem(tview.NewFlex().SetDirection(tview.FlexColumn).
			AddItem(nil, 0, 1, false).
			AddItem(tview.NewFlex().SetDirection(tview.FlexRow).
				AddItem(nil, 0, 1, false).
				AddItem(pathInput, 3, 0, true).
				AddItem(nil, 0, 1, false), 60, 0, true).
			AddItem(nil, 0, 1, false), 0, 1, false).
		AddItem(nil, 0, 1, false)

	return overlay
}

// createHelpModal creates the help modal as a centered overlay
func createHelpModal() *tview.Flex {
	text := tview.NewTextView().
		SetDynamicColors(true).
		SetTextAlign(tview.AlignLeft).
		SetText(
			"[-]c     Copy command to clipboard\n" +
				"[-]a     Add new command\n" +
				"[-]e     Edit command\n" +
				"[-]d     Delete command (with multi-select)\n" +
				"[-]p     Change data path\n" +
				"[-]/     Search/filter commands\n" +
				"[-]?     Show this help\n" +
				"[-]Space Toggle selection for multi-delete\n" +
				"[-]u     Clear selection\n" +
				"[-]q     Quit",
		)

	text.SetBorder(true).
		SetTitle(" Keybindings ").
		SetTitleColor(colorTitle)

	text.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		// Any key closes the help modal
		mainPages.RemovePage("help")
		app.SetFocus(commandList)
		return nil
	})

	// Centered overlay
	overlay := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(nil, 0, 1, false).
		AddItem(tview.NewFlex().SetDirection(tview.FlexColumn).
			AddItem(nil, 0, 1, false).
			AddItem(tview.NewFlex().SetDirection(tview.FlexRow).
				AddItem(nil, 0, 1, false).
				AddItem(text, 15, 0, true).
				AddItem(nil, 0, 1, false), 60, 0, true).
			AddItem(nil, 0, 1, false), 0, 1, false).
		AddItem(nil, 0, 1, false)

	return overlay
}

// createDeleteModal creates the delete confirmation modal (no bg color, no buttons)
// index is the index in filteredItems
func createDeleteModal(filteredIndex int) *tview.Flex {
	filteredItem := filteredItems[filteredIndex]
	// Find the original index in items slice
	originalIndex := -1
	for i, item := range items {
		if item.Cmd == filteredItem.Cmd && item.Desc == filteredItem.Desc {
			originalIndex = i
			break
		}
	}

	text := tview.NewTextView().
		SetDynamicColors(true).
		SetTextAlign(tview.AlignCenter).
		SetText(fmt.Sprintf(" [%s]%s[-]\"?", colorError.String(), filteredItem.Cmd))

	text.SetBorder(true).
		SetTitle(fmt.Sprintf(" Confirm Delete ----- [%s] <Enter> Yes ", colorHelp.String())).
		SetTitleColor(colorTitle)

	text.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyEsc {
			mainPages.RemovePage("delete")
			app.SetFocus(commandList)
			return nil
		}

		if event.Key() == tcell.KeyEnter {
			if originalIndex >= 0 {
				deletedCmd := items[originalIndex].Cmd
				items = append(items[:originalIndex], items[originalIndex+1:]...)

				if err := saveItems(items); err != nil {
					showMessage("Error saving: " + err.Error())
				} else {
					showMessage("Deleted: " + deletedCmd)
					updateList(true)
					if selectedIndex >= len(filteredItems) {
						selectedIndex = len(filteredItems) - 1
					}
				}
			}

			mainPages.RemovePage("delete")
			app.SetFocus(commandList)
			return nil
		}

		return event
	})

	// Centered overlay
	overlay := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(nil, 0, 1, false).
		AddItem(tview.NewFlex().SetDirection(tview.FlexColumn).
			AddItem(nil, 0, 1, false).
			AddItem(tview.NewFlex().SetDirection(tview.FlexRow).
				AddItem(nil, 0, 1, false).
				AddItem(text, 5, 0, true).
				AddItem(nil, 0, 1, false), 50, 0, true).
			AddItem(nil, 0, 1, false), 0, 1, false).
		AddItem(nil, 0, 1, false)

	return overlay
}

// createDeleteModalMulti creates a delete confirmation modal for multiple items
func createDeleteModalMulti(originalIndices []int) *tview.Flex {
	if len(originalIndices) == 0 {
		return nil
	}

	// Build list of commands to delete
	var cmds []string
	for _, idx := range originalIndices {
		if idx >= 0 && idx < len(items) {
			cmds = append(cmds, items[idx].Cmd)
		}
	}

	titleText := fmt.Sprintf("Confirm Delete %d items", len(cmds))
	textContent := ""
	for i, cmd := range cmds {
		if i >= 5 { // limit display to first 5 items
			textContent += fmt.Sprintf("... and %d more\n", len(cmds)-5)
			break
		}
		textContent += fmt.Sprintf("[%s]%s[-]\n", colorError.String(), cmd)
	}

	text := tview.NewTextView().
		SetDynamicColors(true).
		SetTextAlign(tview.AlignCenter).
		SetText(textContent)

	text.SetBorder(true).
		SetTitle(fmt.Sprintf(" %s ----- [%s] <Enter> Yes ", titleText, colorHelp.String())).
		SetTitleColor(colorTitle)

	text.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyEsc {
			mainPages.RemovePage("delete")
			app.SetFocus(commandList)
			return nil
		}

		if event.Key() == tcell.KeyEnter {
			// Delete items from highest index to lowest to avoid shifting
			sort.Slice(originalIndices, func(i, j int) bool {
				return originalIndices[i] > originalIndices[j]
			})
			for _, idx := range originalIndices {
				if idx >= 0 && idx < len(items) {
					items = append(items[:idx], items[idx+1:]...)
				}
			}

			if err := saveItems(items); err != nil {
				showMessage("Error saving: " + err.Error())
			} else {
				showMessage(fmt.Sprintf("Deleted %d items", len(cmds)))
				clearSelection()
				updateList(true)
				if selectedIndex >= len(filteredItems) {
					selectedIndex = len(filteredItems) - 1
				}
			}

			mainPages.RemovePage("delete")
			app.SetFocus(commandList)
			return nil
		}

		return event
	})

	// Centered overlay
	overlay := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(nil, 0, 1, false).
		AddItem(tview.NewFlex().SetDirection(tview.FlexColumn).
			AddItem(nil, 0, 1, false).
			AddItem(tview.NewFlex().SetDirection(tview.FlexRow).
				AddItem(nil, 0, 1, false).
				AddItem(text, 7, 0, true).
				AddItem(nil, 0, 1, false), 60, 0, true).
			AddItem(nil, 0, 1, false), 0, 1, false).
		AddItem(nil, 0, 1, false)

	return overlay
}

// createSearchInput creates the search input field as an overlay
func createSearchInput() *tview.Flex {
	input := tview.NewInputField().SetFieldBackgroundColor(tcell.ColorReset)

	input.SetBorder(true).
		SetTitle(" Search ").
		SetTitleColor(colorTitle).
		SetTitleAlign(tview.AlignLeft)

	input.SetFieldTextColor(colorContent)

	input.SetChangedFunc(func(text string) {
		filterText = text
		updateList(false)
	})

	input.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyEnter || event.Key() == tcell.KeyEsc {
			mainPages.RemovePage("search")
			app.SetFocus(commandList)
			return nil
		}

		// Up/Down arrow to close search and focus list
		if event.Key() == tcell.KeyUp || event.Key() == tcell.KeyDown {
			mainPages.RemovePage("search")
			app.SetFocus(commandList)
			// Pass the key event to the list for navigation
			app.QueueEvent(event)
			return nil
		}

		return event
	})

	overlay := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(nil, 0, 1, false).
		AddItem(tview.NewFlex().SetDirection(tview.FlexColumn).
			AddItem(nil, 0, 1, false).
			AddItem(tview.NewFlex().SetDirection(tview.FlexRow).
				AddItem(nil, 0, 1, false).
				AddItem(input, 3, 0, true).
				AddItem(nil, 0, 1, false), 60, 0, true).
			AddItem(nil, 0, 1, false), 0, 1, false).
		AddItem(nil, 0, 1, false)

	return overlay
}

// copyToClipboard copies the selected command to clipboard
func copyToClipboard() {
	if len(filteredItems) == 0 {
		return
	}

	if selectedIndex >= 0 && selectedIndex < len(filteredItems) {
		cmd := filteredItems[selectedIndex].Cmd
		if err := clipboard.WriteAll(cmd); err == nil {
			showMessage("Copied: " + cmd)
		} else if appScreen != nil {
			// No xclip/xsel/wl-copy available: ask the terminal itself to
			// take the text via OSC 52. The terminal never reports back, so
			// we cannot confirm it landed.
			appScreen.SetClipboard([]byte(cmd))
			showMessage("Copied via terminal: " + cmd)
		} else {
			showMessage("Failed to copy: " + err.Error())
		}
	}
}

// toggleSelection toggles selection of the currently highlighted item
func toggleSelection() {
	if len(filteredItems) == 0 {
		return
	}
	if selectedIndex < 0 || selectedIndex >= len(filteredItems) {
		return
	}

	key := itemKey(filteredItems[selectedIndex])
	if selectedItemKeys[key] {
		delete(selectedItemKeys, key)
	} else {
		selectedItemKeys[key] = true
	}
	updateList(false)
}

// handleGlobalKeys handles global key events
func handleGlobalKeys(event *tcell.EventKey) *tcell.EventKey {
	// Don't handle if we're in a modal or form
	if mainPages.HasPage("add") || mainPages.HasPage("edit") ||
		mainPages.HasPage("changepath") || mainPages.HasPage("delete") ||
		mainPages.HasPage("help") || mainPages.HasPage("search") {
		return event
	}

	// Esc to reset filter
	if event.Key() == tcell.KeyEsc {
		if filterText != "" {
			filterText = ""
			selectedIndex = 0
			updateList(false)
			return nil
		}
	}

	switch event.Rune() {
	case 'q', 'Q':
		app.Stop()
		return nil
	case 'c', 'C':
		copyToClipboard()
		return nil
	case 'a', 'A':
		showAddForm()
		return nil
	case 'e', 'E':
		showEditForm()
		return nil
	case 'd', 'D':
		showDeleteModal()
		return nil
	case 'p', 'P':
		showChangePathForm()
		return nil
	case '/':
		showSearch()
		return nil
	case '?':
		showHelp()
		return nil
	case ' ':
		toggleSelection()
		return nil
	case 'u', 'U':
		clearSelection()
		updateList(false)
		showMessage("Selection cleared")
		return nil
	}

	return event
}

// showAddForm shows the add form modal
func showAddForm() {
	addForm = createEntryForm(EntryFormConfig{
		Mode:        ModeAdd,
		Title:       "Add New Command",
		PageName:    "add",
		InitialCmd:  "",
		InitialDesc: "",
		OnSave: func(cmd, desc string) {
			newItem := Item{Cmd: cmd, Desc: desc}
			items = append(items, newItem)

			if err := saveItems(items); err != nil {
				showMessage("Error saving: " + err.Error())
			} else {
				showMessage("Command added!")
				updateList(true)
			}
		},
		OnCancel: func() {
			// No action needed on cancel for add
		},
	})

	mainPages.AddPage("add", addForm, true, true)
	formContent := addForm.GetItem(1).(*tview.Flex).GetItem(1).(*tview.Flex).GetItem(1).(*tview.Flex)
	cmdInput := formContent.GetItem(0).(*tview.InputField)
	app.SetFocus(cmdInput)
}

// showEditForm shows the edit form modal
func showEditForm() {
	if len(filteredItems) == 0 {
		return
	}

	filteredItem := filteredItems[selectedIndex]
	// Find the original index in items slice
	originalIndex := -1
	for i, item := range items {
		if item.Cmd == filteredItem.Cmd && item.Desc == filteredItem.Desc {
			originalIndex = i
			break
		}
	}

	editForm = createEntryForm(EntryFormConfig{
		Mode:          ModeEdit,
		Title:         "Edit Command",
		PageName:      "edit",
		InitialCmd:    filteredItem.Cmd,
		InitialDesc:   filteredItem.Desc,
		OriginalIndex: originalIndex,
		FilteredIndex: selectedIndex,
		OnSave: func(cmd, desc string) {
			if originalIndex >= 0 {
				items[originalIndex] = Item{Cmd: cmd, Desc: desc}

				if err := saveItems(items); err != nil {
					showMessage("Error saving: " + err.Error())
				} else {
					showMessage("Item updated!")
					updateList(true)
				}
			}
		},
		OnCancel: func() {
			// No action needed on cancel for edit
		},
	})

	mainPages.AddPage("edit", editForm, true, true)
	formContent := editForm.GetItem(1).(*tview.Flex).GetItem(1).(*tview.Flex).GetItem(1).(*tview.Flex)
	cmdInput := formContent.GetItem(0).(*tview.InputField)
	app.SetFocus(cmdInput)
}

// showDeleteModal shows the delete confirmation modal
func showDeleteModal() {
	if len(filteredItems) == 0 {
		return
	}

	// If there are selected items, delete them all
	if len(selectedItemKeys) > 0 {
		// Collect original indices of selected items
		originalIndices := make([]int, 0, len(selectedItemKeys))
		for i, item := range items {
			if selectedItemKeys[itemKey(item)] {
				originalIndices = append(originalIndices, i)
			}
		}
		if len(originalIndices) == 0 {
			return
		}
		deleteModal = createDeleteModalMulti(originalIndices)
	} else {
		deleteModal = createDeleteModal(selectedIndex)
	}
	mainPages.AddPage("delete", deleteModal, true, true)

	textItem := deleteModal.GetItem(1).(*tview.Flex).GetItem(1).(*tview.Flex).GetItem(1).(*tview.TextView)
	app.SetFocus(textItem)
}

// showChangePathForm shows the change path form
func showChangePathForm() {
	changePathFlex = createChangePathOverlay()
	mainPages.AddPage("changepath", changePathFlex, true, true)

	pathInput := changePathFlex.GetItem(1).(*tview.Flex).GetItem(1).(*tview.Flex).GetItem(1).(*tview.InputField)
	app.SetFocus(pathInput)
}

// showHelp shows the help modal
func showHelp() {
	helpModal = createHelpModal()
	mainPages.AddPage("help", helpModal, true, true)

	textItem := helpModal.GetItem(1).(*tview.Flex).GetItem(1).(*tview.Flex).GetItem(1).(*tview.TextView)
	app.SetFocus(textItem)
}

// showSearch shows the search input
func showSearch() {
	searchInput = createSearchInput()
	input := searchInput.GetItem(1).(*tview.Flex).GetItem(1).(*tview.Flex).GetItem(1).(*tview.InputField)
	input.SetText(filterText)

	mainPages.AddPage("search", searchInput, true, true)
	app.SetFocus(input)
}

func printHelp() {
	fmt.Println("Command Manager - TUI for managing commands")
	fmt.Println()
	fmt.Println("Usage:")
	fmt.Println("  cmdmanager [options]")
	fmt.Println()
	fmt.Println("Options:")
	fmt.Println("  -h, --help    Show this help message")
	fmt.Println()
	fmt.Println("Data file path:")
	fmt.Printf("  %s\n", jsonFilePath)
	fmt.Println()
	fmt.Println("Keybindings:")
	fmt.Println("  c    Copy command to clipboard")
	fmt.Println("  a    Add new command")
	fmt.Println("  e    Edit command")
	fmt.Println("  d    Delete command (with multi-select)")
	fmt.Println("  p    Change data path")
	fmt.Println("  /    Search commands")
	fmt.Println("  ?    Show help")
	fmt.Println("  Space Toggle selection for multi-delete")
	fmt.Println("  u    Clear selection")
	fmt.Println("  q    Quit")
}

func main() {
	for _, arg := range os.Args[1:] {
		if arg == "-h" || arg == "--help" {
			printHelp()
			os.Exit(0)
		}
	}

	// Load items
	var err error
	items, err = loadItems()
	if err != nil {
		fmt.Printf("Error loading items: %v\n", err)
		os.Exit(1)
	}

	// Create application
	app = tview.NewApplication()
	tview.Styles.BorderColor = colorBorder
	tview.Styles.PrimitiveBackgroundColor = tcell.ColorReset
	colorContent = detectContentColor()
	tview.Styles.PrimaryTextColor = colorContent

	// Create main layout
	mainFlex = createMainFlex()
	updateList(true)

	// Create pages container
	mainPages = tview.NewPages().
		AddPage("main", mainFlex, true, true)

	// Set up global key handler
	app.SetInputCapture(handleGlobalKeys)

	// Keep a handle on the screen so copyToClipboard can fall back to OSC 52
	if screen, err := tcell.NewScreen(); err == nil {
		appScreen = screen
		app.SetScreen(screen)
	}

	// Set root and run
	if err := app.SetRoot(mainPages, true).EnableMouse(true).Run(); err != nil {
		fmt.Printf("Error running application: %v\n", err)
		os.Exit(1)
	}
}

// detectContentColor picks the text color for the current theme:
// white in dark mode, black in light mode, terminal default if unknown.
func detectContentColor() tcell.Color {
	switch isDarkMode() {
	case 1:
		return tcell.ColorWhite
	case 0:
		return tcell.ColorBlack
	}
	return tcell.ColorReset
}

// isDarkMode returns 1 for dark, 0 for light, -1 if it can't tell.
func isDarkMode() int {
	// Many terminals export COLORFGBG as "fg;bg" (e.g. "15;0").
	if v := os.Getenv("COLORFGBG"); v != "" {
		parts := strings.Split(v, ";")
		if bg, err := strconv.Atoi(parts[len(parts)-1]); err == nil {
			if bg <= 6 || bg == 8 {
				return 1
			}
			return 0
		}
	}
	// Fall back to the macOS system appearance.
	if runtime.GOOS == "darwin" {
		out, err := exec.Command("defaults", "read", "-g", "AppleInterfaceStyle").Output()
		if err == nil && strings.Contains(strings.ToLower(string(out)), "dark") {
			return 1
		}
		return 0 // key is absent in light mode
	}
	return -1
}
