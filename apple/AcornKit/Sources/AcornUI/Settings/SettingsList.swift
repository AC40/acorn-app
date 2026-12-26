#if os(iOS)
import SwiftUI

/// iPhone: settings as a list of sections.
public struct SettingsList: View {
    @Environment(AppModel.self) private var app
    @State private var writesFeedback = false
    @State private var query = ""
    public init() {}
    private var isSearching: Bool { !query.trimmingCharacters(in: .whitespaces).isEmpty }

    public var body: some View {
        List {
            if let store = app.store, !isSearching {
                Section {
                    HStack(spacing: 12) {
                        AcornMark().frame(width: 40, height: 40)
                        VStack(alignment: .leading, spacing: 2) {
                            Text(store.serverInfo?.name ?? store.account.serverName).font(.acornHeadline)
                            Text(ServerAddress.display(store.account.serverURL))
                                .font(.acornCaption.monospaced()).foregroundStyle(AcornColor.inkSecondary)
                                .lineLimit(1).truncationMode(.middle)
                        }
                        Spacer()
                        ServerStatusBadge()
                    }
                    .padding(.vertical, 4)
                }
                .listRowBackground(AcornColor.surface)
            }
            if !isSearching {
                ForEach(SettingsCategory.allCases) { category in
                    ListGroup(category.title) {
                        ForEach(app.pages(category)) { s in
                            ListPageRow(symbol: s.symbol, tint: s.tint, title: s.title, isOpen: app.phoneSettingsPath.first == s) {
                                app.phoneSettingsPath.append(s)
                            } detail: {
                                if s == .agents, let store = app.store { AgentUpdatesBadge().environment(store) }
                            }
                            .accessibilityIdentifier("settings.page.\(s.rawValue)")
                        }
                    }
                }
                .listRowBackground(AcornColor.surface)
                Section {
                    ListPageRow(symbol: AppAction.feedback.symbol, tint: AcornColor.accent, title: String(localized: "Send Feedback"), showsArrow: false) { writesFeedback = true }
                    .accessibilityIdentifier("settings.feedback")
                }
                .listRowBackground(AcornColor.surface)
            } else {
                results
            }
        }
        .scrollContentBackground(.hidden)
        .background(AcornColor.page)
        .navigationTitle("Settings")
        .sheet(isPresented: $writesFeedback) { FeedbackSheet() }
        .searchable(text: $query, prompt: "Search settings")
        .navigationDestination(for: SettingsSection.self) { s in SettingsPhonePage(section: s) }
    }

    @ViewBuilder private var results: some View {
        let hits = app.searchSettings(query)
        Section {
            if hits.isEmpty {
                Text("No setting found. Try another word.").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
            }
            ForEach(hits) { hit in
                ListPageRow(symbol: hit.symbol, tint: hit.tint, title: hit.title, text: hit.path == hit.title ? nil : hit.path) { app.open(setting: hit) }
            }
        }
        .listRowBackground(AcornColor.surface)
    }
}

/// iPhone: one page of Settings, with the row a search hit asked for.
private struct SettingsPhonePage: View {
    var section: SettingsSection
    @Environment(AppModel.self) private var app
    @State private var target: SettingsTarget?
    @State private var token = 0

    var body: some View {
        SettingsPageScroll(target: target?.spot, token: token) {
            VStack(alignment: .leading, spacing: 16) {
                SettingsPurpose(section: section).acornPageNote()
                SettingsSectionView(section)
            }
            .padding(16)
        }
        .background(AcornColor.page)
        .navigationTitle(section.title)
        .acornInlineTitle()
        .onAppear { take() }
        .onChange(of: app.settingsToken) { take() }
    }

    private func take() {
        guard let t = app.settingsTarget, t.section == section else { return }
        app.settingsTarget = nil
        target = t
        token += 1
    }
}
#endif
