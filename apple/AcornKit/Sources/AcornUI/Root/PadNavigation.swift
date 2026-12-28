import SwiftUI
#if canImport(UIKit)
import UIKit
#endif

extension AppAction {
    var worksHere: Bool {
        #if os(macOS)
        true
        #else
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
    public var chatOnScreen: String? {
        if isWide { return openTask ?? currentChat?.id }
        return phoneTab == .bots ? phonePath.last?.id : nil
    }

    func performFromMenu(_ action: AppAction) { withSelection { $0.perform(action) } }

    func openFromMenu(chat id: String) { withSelection { $0.open(chat: id) } }

    private func withSelection(_ act: (AppModel) -> Void) {
        guard !isWide else { return act(self) }
        if phoneTab == .bots, phonePath.isEmpty { selection = nil } else { selectWhatTabsShow() }
        let before = selection
        act(self)
        if selection != before { showSelectionInTabs() }
    }

    func setWide(_ wide: Bool) {
        guard wide != isWide else { return }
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
        if phonePath.isEmpty { botListOnScreen = true }
    }
}
#endif
