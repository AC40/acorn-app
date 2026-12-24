import SwiftUI
#if canImport(UIKit)
import UIKit
#endif

// An iPad window has a sidebar, or, when it is narrow, the iPhone's tabs.
// `selection` says what is open beside the sidebar, the tabs have paths of
// their own. When the width changes, one is made from the other, so that the
// same chat, page or task stays open.

extension AppAction {
    /// The iPad has one window, shows its shortcuts itself (hold ⌘), and has
    /// no menu for keys.
    var worksHere: Bool {
        #if os(macOS)
        true
        #else
        // The text size of an iPad is set in iOS; the others need windows.
        ![.openWindow, .shortcuts, .quickMessage, .captureWindow, .captureArea, .textLarger, .textSmaller, .textNormal].contains(self)
        #endif
    }
}

#if os(macOS)
extension AppModel {
    func performFromMenu(_ action: AppAction) { ChatWindow.front(self).perform(action) }

    func openFromMenu(chat id: String) {
        open(chat: id)
        showMainWindow?()
    }
}
#else
extension AppModel {
    /// There is a sidebar and room for the details beside the chat.
    var hasPanel: Bool { isWide && panelFits }

    /// The bot, group or task on screen.
    public var chatOnScreen: String? {
        if isWide { return openTask ?? currentChat?.id }
        return phoneTab == .bots ? phonePath.last : nil
    }

    /// A tap on the chat's title: its details, beside it or as a page.
    func showInfo(_ page: Binding<Bool>) {
        if hasPanel { Motion.toggle(opening: !showsSidePanel) { showsSidePanel.toggle() } } else { page.wrappedValue = true }
    }

    // MARK: Keyboard and menus

    func performFromMenu(_ action: AppAction) { withSelection { $0.perform(action) } }

    func openFromMenu(chat id: String) { withSelection { $0.open(chat: id) } }

    /// Actions work on `selection`. With tabs it is read from them first, and
    /// what the action opened is shown in them.
    private func withSelection(_ act: (AppModel) -> Void) {
        guard !isWide else { return act(self) }
        // On the list no chat is open, whatever was open before.
        if phoneTab == .bots, phonePath.isEmpty { selection = nil } else { selectWhatTabsShow() }
        let before = selection
        act(self)
        if selection != before { showSelectionInTabs() }
    }

    // MARK: Another width

    func setWide(_ wide: Bool) {
        guard wide != isWide else { return }
        // No slide from one layout to the other: it follows the edge of the window.
        var t = Transaction()
        t.disablesAnimations = true
        withTransaction(t) {
            if wide {
                selectWhatTabsShow()
                if phoneTab == .settings { showsPadSettings = true }
                botListOnScreen = false
                isWide = true
            } else {
                isWide = false
                showSelectionInTabs()
                if showsPadSettings {
                    showsPadSettings = false
                    phoneTab = .settings
                }
            }
        }
    }

    private func selectWhatTabsShow() {
        switch phoneTab {
        case .bots:
            guard let chat = phonePath.first.flatMap({ store?.chat($0) }) else { return }
            selection = chat.sidebarItem
            if let last = phonePath.last, last != chat.id { openTask = last }
        case .inbox: selection = .inbox
        case .library: if let phoneLibraryPage { selection = phoneLibraryPage }
        case .settings: break
        }
    }

    private func showSelectionInTabs() {
        switch selection {
        case .bot(let id)?, .group(let id)?:
            phoneTab = .bots
            phonePath = [id] + (openTask.map { [$0] } ?? [])
            botListOnScreen = false
        case .inbox?, nil: phoneTab = .inbox
        case .page(let id)?: phonePage = id
        case .meeting(let id)?:
            phoneTab = .library
            phoneLibraryPage = selection
            var path = NavigationPath([PhoneLibrary.Page.meetings])
            path.append(MeetingRoute(id: id))
            phoneLibraryPath = path
        default:
            guard let page = PhoneLibrary.Page.allCases.first(where: { $0.sidebarItem == selection }) else { return }
            phoneTab = .library
            phoneLibraryPage = selection
            var path = NavigationPath([page])
            if let openTask { path.append(TaskRoute(id: openTask)) }
            phoneLibraryPath = path
        }
        // The tab bar belongs to the lists, not to an open chat.
        if phonePath.isEmpty { botListOnScreen = true }
    }
}

extension PhoneLibrary.Page {
    var sidebarItem: SidebarItem {
        switch self {
        case .routines: .routines
        case .meetings: .meetings
        case .tasks: .tasks
        case .files: .files
        case .pages: .pages
        case .skills: .skills
        case .usage: .usage
        case .connections: .connections
        case .secrets: .secrets
        }
    }

    var title: String {
        switch self {
        case .routines: "Routines"
        case .meetings: "Meetings"
        case .tasks: "Tasks"
        case .files: "Files"
        case .pages: "Pages"
        case .skills: "Skills"
        case .usage: "Usage"
        case .connections: "Connections"
        case .secrets: "Secrets"
        }
    }

    var symbol: String {
        switch self {
        case .routines: "clock.arrow.circlepath"
        case .meetings: "person.wave.2.fill"
        case .tasks: "square.stack.3d.up.fill"
        case .files: "folder.fill"
        case .pages: "doc.richtext.fill"
        case .skills: "sparkles"
        case .usage: "chart.bar.fill"
        case .connections: "puzzlepiece.extension.fill"
        case .secrets: "key.fill"
        }
    }

    var tint: Color {
        switch self {
        case .routines, .pages: AcornColor.sky
        case .tasks, .files, .usage: AcornColor.accent
        case .skills: AcornColor.moss
        case .connections, .meetings: AcornColor.plum
        case .secrets: AcornColor.amber
        }
    }
}
#endif
