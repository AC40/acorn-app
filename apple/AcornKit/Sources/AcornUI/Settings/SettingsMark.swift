import SwiftUI

extension EnvironmentValues {
    @Entry var settingsTarget: SettingsSpot? = nil
    @Entry var settingsTargetMoved: () -> Void = {}
    @Entry var settingsGroupTitle: String? = nil
}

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
    func settingsMark(_ title: String) -> some View { modifier(SettingsMark(row: title)) }
}

struct SettingsPageScroll<Content: View>: View {
    var target: SettingsSpot?
    var token: Int
    var isPastHero: Binding<Bool> = .constant(false)
    @ViewBuilder var content: Content
    @State private var shown: SettingsSpot?
    @State private var found: Int?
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
    public func openSettings(_ target: SettingsTarget) {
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

    public func open(setting: SettingsEntry) {
        switch setting.place {
        case .settings(let target): openSettings(target)
        case .bot(let section, let row):
            guard let bot = selectedBot ?? store?.bots.first else { return }
            openBotSettings(bot.id, section, row: row)
        }
    }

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

    @discardableResult
    public func openSetting(matching query: String) -> Bool {
        guard let hit = searchSettings(query).first else { return false }
        open(setting: hit)
        return true
    }
}
