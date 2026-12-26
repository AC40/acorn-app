import SwiftUI

/// A bot needs a password, token or key. The value goes from this field to
/// the server's vault; the bot only learns that it is there.
struct SecretRequestForm: View {
    var request: ApprovalRequest
    var bot: String
    var busy: Bool
    var save: (String, Bool) -> Void
    var dismiss: () -> Void

    @State private var value = ""
    @State private var allBots = false
    @FocusState private var focused: Bool

    private var ask: SecretAsk? { request.secretRequest }
    private var link: URL? {
        // Only a web page: the address comes from the bot.
        guard let url = ask?.url.flatMap(URL.init(string:)), url.scheme == "https", url.host() != nil else { return nil }
        return url
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            if let label = ask?.label, !label.isEmpty {
                Text(label).font(.acornCallout).foregroundStyle(AcornColor.ink).fixedSize(horizontal: false, vertical: true)
            }
            SecureField(ask?.replaces == true ? "New value" : "Value", text: $value)
                .textFieldStyle(.plain)
                .font(.acornCallout)
                .padding(.horizontal, 10).padding(.vertical, 7)
                .acornWell(radius: Radius.s, stroke: AcornColor.hairline)
                .focused($focused)
                .onSubmit(submit)
                .accessibilityLabel("Value of \(ask?.name ?? String(localized: "the secret"))")
            if let link {
                Link(destination: link) {
                    // The whole host, so nobody lands on a look-alike page.
                    Label("Get it at \(link.host() ?? "")", systemImage: "arrow.up.right.square")
                }
                .font(.acornCaption.weight(.medium))
                .foregroundStyle(AcornColor.accent)
                .help(link.absoluteString)
            }
            if ask?.replaces != true {
                Toggle("Other bots may use it too", isOn: $allBots)
                    .toggleStyle(.switch).controlSize(.mini).tint(AcornColor.moss)
                    .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                    .fixedSize()
                    .spokenAsOneSwitch()
            }
            HStack(spacing: 8) {
                Button(action: submit) {
                    HStack(spacing: 5) {
                        if busy { ProgressView().controlSize(.mini) }
                        Text("Save to vault")
                    }
                }
                .buttonStyle(.acornPrimary(small: true))
                .disabled(isEmpty)
                Button("Not Now", action: dismiss).buttonStyle(.acornSecondary(small: true))
            }
            Label("\(bot) never sees the value, only its name.", systemImage: "lock.fill")
                .font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
        }
        .onDisappear { value = "" }
    }

    private var isEmpty: Bool { value.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }

    private func submit() {
        guard !isEmpty, !busy else { return }
        save(value, allBots)
    }
}
