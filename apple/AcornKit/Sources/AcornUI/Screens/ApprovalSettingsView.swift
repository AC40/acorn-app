import SwiftUI

/// Settings › Approvals: the safety check, what was decided
/// without the user, the rules, and how long a card waits.
struct ApprovalSettingsView: View {
    @Environment(AcornStore.self) private var store

    var body: some View {
        VStack(alignment: .leading, spacing: 22) {
            if store.maySetUp {
                SafetySettingsGroup()
                DecisionsRow(botId: nil)
                // Without suggestions the first one is empty: no gap for it.
                VStack(alignment: .leading, spacing: 0) {
                    RuleSuggestionsGroup()
                    RulesEditor(botId: nil)
                }
                ApprovalWaitSetting()
            }
            RiskyApprovalSetting()
        }
    }
}

struct ApprovalWaitSetting: View {
    @Environment(AcornStore.self) private var store
    @State private var seconds: Int?
    @State private var error: AcornError?

    var body: some View {
        SettingsGroup(String(localized: "Timeout"), footer: String(localized: "After timeout, the bot continues without the action. Open requests keep their original timeout.")) {
            SettingsRow(icon: "clock", iconTint: AcornColor.amber, title: String(localized: "Request timeout")) {
                if let seconds {
                    PopUpPicker(String(localized: "Request timeout"), selection: Binding(get: { seconds }, set: { save($0) })) {
                        ForEach(ApprovalSettings.choices, id: \.self) { Text(ApprovalSettings.title($0)).tag($0) }
                    }
                    .labelsHidden().fixedSize()
                    .accessibilityLabel("Approval timeout")
                } else if error == nil {
                    ProgressView().controlSize(.small)
                }
            }
            if let error { ErrorMessageView(error) { Task { await load() } }.groupRow(vertical: 12) }
        }
        .task { await load() }
    }

    private func load() async {
        error = nil
        do { seconds = try await store.api.approvalSettings().waitSeconds } catch {
            self.error = AcornError.from(error)
        }
    }

    private func save(_ value: Int) {
        let before = seconds
        seconds = value
        error = nil
        Task {
            do { seconds = try await store.api.updateApprovalSettings(.init(waitSeconds: value)).waitSeconds } catch {
                seconds = before
                self.error = AcornError.from(error)
            }
        }
    }
}
