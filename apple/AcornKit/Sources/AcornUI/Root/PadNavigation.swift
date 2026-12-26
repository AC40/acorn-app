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
    /// The bot, group or task on screen.
    public var chatOnScreen: String? {
        if isWide { return openTask ?? currentChat?.id }
        return phoneTab == .bots ? phonePath.last?.id : nil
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
            guard case .chat(let id)? = phonePath.first, let chat = store?.chat(id) else { return }
            selection = chat.sidebarItem
            if case .task(let id)? = phonePath.last { panel = .task(id) }
        case .inbox: selection = .inbox
        case .library: if let phoneLibraryPage { selection = phoneLibraryPage }
        case .settings: break
        }
    }

    private func showSelectionInTabs() {
        switch selection {
        case .bot(let id)?, .group(let id)?:
            phoneTab = .bots
            phonePath = [.chat(id)] + (openTask.map { [.task($0)] } ?? [])
            botListOnScreen = false
        case .inbox?, nil: phoneTab = .inbox
        case .page(let id)?: phonePage = id
        case .meeting(let id)?:
            phoneTab = .library
            phoneLibraryPage = selection
            var path = NavigationPath([LibraryPage.meetings])
            path.append(MeetingRoute(id: id))
            phoneLibraryPath = path
        case .library(let page)?:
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
#endif
