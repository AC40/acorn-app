import SwiftUI

extension EnvironmentValues {
    /// The row or group that a search hit points at, while it glows.
    @Entry var settingsTarget: SettingsTarget? = nil
    /// The title of the group a row is in.
    @Entry var settingsGroupTitle: String? = nil
}

/// Lets a search hit find this row: `SettingsRow` and `SettingsGroup` have it
/// already, by their title; a row of another kind uses `settingsMark`.
struct SettingsMark: ViewModifier {
    static let id = "settings.target"
    var group: String?
    var row: String?
    @Environment(\.settingsTarget) private var target
    @Environment(\.settingsGroupTitle) private var ownGroup

    private var isTarget: Bool {
        guard let target else { return false }
        if let row { return target.row == row && (target.group == nil || ownGroup == nil || target.group == ownGroup) }
        return target.row == nil && target.group != nil && target.group == group
    }

    func body(content: Content) -> some View {
        content
            .background {
                if isTarget {
                    RoundedRectangle(cornerRadius: Radius.m, style: .continuous).fill(AcornColor.accentSoft)
                        .acornOutline(radius: Radius.m, stroke: AcornColor.accent, lineWidth: 1.5)
                        .padding(row == nil ? -6 : 2)
                        .id(Self.id)
                        .transition(.opacity)
                        .accessibilityHidden(true)
                }
            }
    }
}

extension View {
    /// Search in Settings finds this row by its title.
    func settingsMark(_ title: String) -> some View { modifier(SettingsMark(row: title)) }
}

/// A page of Settings that scrolls to the row a search hit names and lets it
/// glow for a moment.
struct SettingsPageScroll<Content: View>: View {
    var target: SettingsTarget?
    /// Changes with each hit, also when it is the same row again.
    var token: Int
    @ViewBuilder var content: Content
    @State private var shown: SettingsTarget?

    var body: some View {
        ScrollViewReader { proxy in
            ScrollView { content.environment(\.settingsTarget, shown) }
                .task(id: token) {
                    guard let target, target.group != nil || target.row != nil else { shown = nil; return }
                    shown = target
                    // Some rows come a moment later, from the server.
                    for wait in [30, 120, 300, 600] {
                        try? await Task.sleep(for: .milliseconds(wait))
                        guard !Task.isCancelled else { return }
                        proxy.scrollTo(SettingsMark.id, anchor: .center)
                    }
                    try? await Task.sleep(for: .seconds(1.6))
                    guard !Task.isCancelled else { return }
                    withAnimation(.easeOut(duration: 0.6)) { shown = nil }
                }
        }
    }
}

extension AppModel {
    /// Opens a page of Settings, and shows the row.
    public func openSettings(_ target: SettingsTarget) {
        settingsTarget = target
        settingsToken += 1
        #if os(macOS)
        openSettingsWindow?()
        #else
        phoneSettingsPath = [target.section.parent, target.section].compactMap { $0 }
        openSettings()
        #endif
    }

    /// Opens a found setting. One in a bot's settings opens for the bot that
    /// is selected, else for the first.
    public func open(setting: SettingsEntry) {
        switch setting.place {
        case .settings(let target): openSettings(target)
        case .bot(let section):
            guard let bot = selectedBot ?? store?.bots.first else { return }
            openBotSettings(bot.id, section)
        }
    }

    /// Opens a bot's settings, also from the Settings window.
    func openBotSettings(_ id: String, _ section: BotSettingsSection) {
        #if os(macOS)
        showMainWindow?()
        #endif
        #if os(iOS)
        if showsPadSettings {
            // One sheet after the other: iOS shows no second one beside the first.
            showsPadSettings = false
            Task {
                try? await Task.sleep(for: .milliseconds(500))
                botSettings = .init(botId: id, section: section)
            }
            return
        }
        #endif
        botSettings = .init(botId: id, section: section)
    }

    /// Opens a page of the Library, also from Settings.
    func openLibrary(_ item: SidebarItem) {
        #if os(macOS)
        showMainWindow?()
        #else
        showsPadSettings = false
        if let page = PhoneLibrary.Page.allCases.first(where: { $0.sidebarItem == item }) {
            phoneTab = .library
            phoneLibraryPath = NavigationPath([page])
        }
        #endif
        selection = item
    }

    /// Opens the first setting a search finds; false when there is none.
    @discardableResult
    public func openSetting(matching query: String) -> Bool {
        guard let hit = SettingsCatalog.search(query).first else { return false }
        open(setting: hit)
        return true
    }
}
