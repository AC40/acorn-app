import SwiftUI

/// Settings › Approvals: the safety check, what was decided
/// without the user, the rules, and how long a card waits.
struct ApprovalSettingsView: View {
    var body: some View {
        VStack(alignment: .leading, spacing: 22) {
            SafetySettingsGroup()
            DecisionsRow(botId: nil)
            RulesEditor(botId: nil)
            ApprovalWaitSetting()
        }
    }
}

struct ApprovalWaitSetting: View {
    @Environment(AcornStore.self) private var store
    @State private var seconds: Int?
    @State private var error: AcornError?
    /// A server from before this setting.
    @State private var missing = false

    var body: some View {
        if !missing {
            SettingsGroup("Waiting", footer: "When the time is up, the bot goes on without the action. On the ended card, “Ask Again” gives it back to the bot. Cards that are open now keep their time.") {
                SettingsRow(icon: "clock", iconTint: AcornColor.amber, title: "A card waits", subtitle: "Then it ends without an answer.") {
                    if let seconds {
                        PopUpPicker("A card waits", selection: Binding(get: { seconds }, set: { save($0) })) {
                            ForEach(ApprovalSettings.choices, id: \.self) { Text(ApprovalSettings.title($0)).tag($0) }
                        }
                        .labelsHidden().fixedSize()
                        .accessibilityLabel("How long a card waits")
                    } else if error == nil {
                        ProgressView().controlSize(.small)
                    }
                }
                if let error { ErrorMessageView(error) { Task { await load() } }.padding(12) }
            }
            .task { await load() }
        }
    }

    private func load() async {
        error = nil
        do { seconds = try await store.api.approvalSettings().waitSeconds } catch {
            let e = AcornError.from(error)
            if e.code == "not_found" { missing = true } else { self.error = e }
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
