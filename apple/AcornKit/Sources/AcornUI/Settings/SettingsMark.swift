import SwiftUI

extension EnvironmentValues {
    /// The row or group that a search hit points at, while it glows.
    @Entry var settingsTarget: SettingsSpot? = nil
    /// Called when that row has a place on the page, and when the place changes.
    @Entry var settingsTargetMoved: () -> Void = {}
    /// The title of the group a row is in.
    @Entry var settingsGroupTitle: String? = nil
}

/// Lets a search hit find this row: `SettingsRow` and `SettingsGroup` have it
/// already, by their title; a row of another kind uses `settingsMark`.
struct SettingsMark: ViewModifier {
    static let id = "settings.target", page = "settings.page"
    var group: String?
    var row: String?
    @Environment(\.settingsTarget) private var target
    @Environment(\.settingsTargetMoved) private var moved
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
                        .onGeometryChange(for: CGFloat.self) { $0.frame(in: .named(Self.page)).minY } action: { _ in moved() }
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
    var target: SettingsSpot?
    /// Changes with each hit, also when it is the same row again.
    var token: Int
    /// The reader has scrolled past the large title of the page.
    var isPastHero: Binding<Bool> = .constant(false)
    @ViewBuilder var content: Content
    @State private var shown: SettingsSpot?
    /// The hit whose row is on the page. Some rows come later, from the server.
    @State private var found: Int?
    /// The user scrolls: from then on the page stays where they put it.
    @State private var isLeftAlone = false

    var body: some View {
        ScrollViewReader { proxy in
            ScrollView {
                content.coordinateSpace(.named(SettingsMark.page))
                    .environment(\.settingsTarget, shown)
                    .environment(\.settingsTargetMoved) { show(proxy) }
            }
            .onScrollGeometryChange(for: Bool.self) { $0.contentOffset.y + $0.contentInsets.top > SettingsHero.height } action: { _, past in isPastHero.wrappedValue = past }
            .onScrollPhaseChange { _, phase in if phase == .interacting { isLeftAlone = true } }
            .onChange(of: token, initial: true) {
                isLeftAlone = false
                // The same row again does not move, so it says nothing.
                if let target, target == shown { show(proxy) }
                shown = target
            }
            .task(id: found) {
                guard found != nil else { return }
                try? await Task.sleep(for: .seconds(2.6))
                guard !Task.isCancelled else { return }
                withAnimation(.easeOut(duration: 0.6)) { shown = nil }
            }
        }
    }

    private func show(_ proxy: ScrollViewProxy) {
        found = token
        if !isLeftAlone { proxy.scrollTo(SettingsMark.id, anchor: .center) }
    }
}

extension AppModel {
    /// Opens a page of Settings, and shows the row.
    public func openSettings(_ target: SettingsTarget) {
        // A limited device has no such page: the one that says why.
        let target = store?.shows(target.section) == false ? SettingsTarget(.devices) : target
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
        case .bot(let section, let row):
            guard let bot = selectedBot ?? store?.bots.first else { return }
            openBotSettings(bot.id, section, row: row)
        }
    }

    /// Opens a bot's settings, also from the Settings window.
    func openBotSettings(_ id: String, _ section: BotSettingsSection, row: String? = nil) {
        let request = BotSettingsRequest(botId: id, section: section, spot: row.map { SettingsSpot(row: $0) })
        #if os(macOS)
        showMainWindow?()
        #endif
        #if os(iOS)
        if showsPadSettings {
            // One sheet after the other: iOS shows no second one beside the first.
            showsPadSettings = false
            botSettingsAfterPadSettings = request
            return
        }
        #endif
        botSettings = request
    }

    /// Opens a page of the Library, also from Settings.
    func openLibrary(_ page: LibraryPage) {
        #if os(macOS)
        showMainWindow?()
        #else
        showsPadSettings = false
        phoneTab = .library
        phoneLibraryPath = NavigationPath([page])
        #endif
        selection = .library(page)
    }

    /// Opens the first setting a search finds; false when there is none.
    @discardableResult
    public func openSetting(matching query: String) -> Bool {
        guard let hit = searchSettings(query).first else { return false }
        open(setting: hit)
        return true
    }
}
