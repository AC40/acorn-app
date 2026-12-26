import SwiftUI

/// Settings › Notifications › ntfy: the server sends the notifications to the
/// free ntfy app, for an iPhone whose Acorn cannot get any.
struct NtfySettingsView: View {
    @Environment(AcornStore.self) private var store
    @State private var settings: NtfySettings?
    @State private var loadError: AcornError?
    @State private var error: AcornError?
    @State private var testing = false
    @State private var tested = false
    @State private var editsServer = false
    @State private var asksNewTopic = false

    var body: some View {
        VStack(alignment: .leading, spacing: 22) {
            if let s = settings {
                page(s)
            } else if let loadError {
                ErrorMessageView(loadError) { Task { await load() } }
            } else {
                SkeletonRows(count: 4, avatar: false)
            }
        }
        .animation(Motion.standard, value: settings)
        .task { await load() }
        .sheet(isPresented: $editsServer) {
            if let settings { NtfyServerSheet(settings: settings) { self.settings = $0 } }
        }
    }

    @ViewBuilder private func page(_ s: NtfySettings) -> some View {
        SettingsGroup(footer: String(localized: "While you use Acorn on any device, nothing is sent. Approve in Acorn: ntfy only leads you there.")) {
            SettingsRow(title: String(localized: "Notifications through ntfy"), subtitle: String(localized: "For an iPhone on which Acorn was installed with a free Apple account: Apple gives it no notifications then. Your server sends them to the free ntfy app.")) {
                toggle(String(localized: "Notifications through ntfy"), s.enabled, id: "enabled") { NtfyInput(enabled: $0) }
            }
            if s.enabled, let problem = s.problem {
                RowDivider()
                Label(problem, systemImage: "exclamationmark.triangle")
                    .font(.acornCaption).foregroundStyle(AcornColor.rust)
                    .fixedSize(horizontal: false, vertical: true)
                    .groupRow(vertical: Space.s + 2)
                    .transition(.reveal)
            }
        }
        if let error { ErrorMessageView(error).transition(.reveal) }
        if s.enabled {
            phone(s).transition(.reveal)
            SettingsGroup(String(localized: "Send through ntfy"), footer: String(localized: "A bot whose notifications are off sends nothing here either.")) {
                SettingsRow(title: String(localized: "Full text in ntfy"), subtitle: s.fullText
                            ? String(localized: "What the bot says is in the message. Whoever runs \(s.host) can read it.")
                            : String(localized: "Off: only “Clover needs your approval”. On: also what it is about, and whoever runs \(s.host) can read it.")) {
                    toggle(String(localized: "Full text in ntfy"), s.fullText, id: "fullText") { NtfyInput(fullText: $0) }
                }
                RowDivider()
                SettingsRow(title: String(localized: "Approvals and questions")) { toggle(String(localized: "Approvals and questions"), s.approvals, id: "approvals") { NtfyInput(approvals: $0) } }
                RowDivider()
                SettingsRow(title: String(localized: "Answers")) { toggle(String(localized: "Answers"), s.answers, id: "answers") { NtfyInput(answers: $0) } }
                RowDivider()
                SettingsRow(title: String(localized: "Notes and routine results")) { toggle(String(localized: "Notes and routine results"), s.notes, id: "notes") { NtfyInput(notes: $0) } }
                RowDivider()
                SettingsRow(title: String(localized: "Errors")) { toggle(String(localized: "Errors"), s.errors, id: "errors") { NtfyInput(errors: $0) } }
            }
            .transition(.reveal)
            SettingsGroup(footer: s.isPublicServer ? nil : String(localized: "An iPhone gets messages from your own server only when `upstream-base-url: \"https://ntfy.sh\"` is in its server.yml. ntfy.sh then sees that something came, not what.")) {
                SettingsRow(title: String(localized: "ntfy server"), subtitle: s.host + (s.hasToken ? " · " + String(localized: "with an access token") : "")) {
                    Button("Change…") { editsServer = true }.buttonStyle(.acornSecondary(small: true))
                        .accessibilityLabel("Change the ntfy server")
                }
                RowDivider()
                SettingsRow(title: String(localized: "New ntfy topic"), subtitle: String(localized: "Who knows the topic can read along. Make a new one if somebody else has seen it.")) {
                    Button("New Topic…") { asksNewTopic = true }.buttonStyle(.acornSecondary(small: true))
                        .confirmationDialog("Make a new topic?", isPresented: $asksNewTopic, titleVisibility: .visible) {
                            Button("New Topic") { change(NtfyInput(topic: "")) }
                        } message: {
                            Text("Nothing more goes to the old one. Subscribe to the new topic in ntfy, on each of your phones.")
                        }
                }
            }
            .transition(.reveal)
        }
    }

    private func phone(_ s: NtfySettings) -> some View {
        SettingsGroup(String(localized: "On your phone")) {
            HStack(alignment: .top, spacing: Space.l) {
                #if os(macOS)
                if let qr = QRCode.image(for: s.subscribeUrl) {
                    qr.interpolation(.none).resizable().frame(width: 96, height: 96)
                        .padding(6).background(.white, in: RoundedRectangle(cornerRadius: Radius.s))
                        .accessibilityLabel("QR code with the address of the topic")
                }
                #endif
                VStack(alignment: .leading, spacing: Space.s) {
                    Text(steps(s))
                        .font(.acornCallout).foregroundStyle(AcornColor.ink)
                        .fixedSize(horizontal: false, vertical: true)
                    Text(s.topic).font(.acornMono).foregroundStyle(AcornColor.ink).textSelection(.enabled)
                        .fixedSize(horizontal: false, vertical: true)
                        .accessibilityLabel("Topic: \(s.topic)")
                    FlowLayout(spacing: Space.s) {
                        Button("Copy Topic") { Clipboard.copy(s.topic); Haptics.success() }.buttonStyle(.acornPrimary(small: true))
                        if !s.isPublicServer {
                            Button("Copy Server") { Clipboard.copy(s.server); Haptics.success() }.buttonStyle(.acornSecondary(small: true))
                        }
                        Link("Get ntfy", destination: Self.appStore).buttonStyle(.acornSecondary(small: true))
                    }
                }
                Spacer(minLength: 0)
            }
            .padding(Space.m)
            RowDivider()
            SettingsRow(title: String(localized: "Test ntfy"), subtitle: tested ? String(localized: "Sent. It should be on your phone now.") : String(localized: "Sends one message to your phone.")) {
                Button(testing ? "Sending…" : "Send Test") { test() }
                    .buttonStyle(.acornSecondary(small: true)).disabled(testing)
                    .accessibilityIdentifier("settings.ntfy.test")
            }
        }
    }

    private static let appStore = URL(string: "https://apps.apple.com/app/ntfy/id1625396347")!

    private func steps(_ s: NtfySettings) -> String {
        var text = String(localized: "1. Install the ntfy app.\n2. Tap + in it and enter this topic.")
        if !s.isPublicServer { text += " " + String(localized: "Turn on “Use another server” and enter \(s.server).") }
        #if os(macOS)
        text += "\n" + String(localized: "The code opens the topic in the browser of your phone, to copy it there.")
        #endif
        return text
    }

    private func toggle(_ title: String, _ on: Bool, id: String, _ input: @escaping (Bool) -> NtfyInput) -> some View {
        Toggle(title, isOn: Binding(get: { on }, set: { change(input($0)) }))
            .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
            .accessibilityIdentifier("settings.ntfy.\(id)")
    }

    private func load() async {
        do {
            settings = try await store.api.ntfy()
            loadError = nil
        } catch { loadError = AcornError.from(error) }
    }

    private func change(_ input: NtfyInput) {
        Task {
            do {
                settings = try await store.api.setNtfy(input)
                error = nil
                tested = false
            } catch { self.error = AcornError.from(error) }
        }
    }

    private func test() {
        testing = true
        Task {
            do {
                settings = try await store.api.testNtfy()
                error = nil
                tested = true
                Haptics.success()
            } catch {
                self.error = AcornError.from(error)
                tested = false
                Haptics.warning()
            }
            testing = false
        }
    }
}

/// Another ntfy server, and the token it wants.
private struct NtfyServerSheet: View {
    var settings: NtfySettings
    var saved: (NtfySettings) -> Void
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @State private var server = ""
    @State private var token = ""
    @State private var removesToken = false
    @State private var saving = false
    @State private var error: AcornError?

    var body: some View {
        SheetScaffold(String(localized: "ntfy Server"), size: CGSize(width: 500, height: 400), confirm: SheetConfirm(String(localized: "Save"), disabled: saving, action: save)) {
            Form {
                Section {
                    TextField("Address", text: $server, prompt: Text(NtfySettings.publicServer))
                        .autocorrectionDisabled()
                        #if os(iOS)
                        .textInputAutocapitalization(.never).keyboardType(.URL)
                        #endif
                } footer: {
                    Text("Leave it at ntfy.sh, or enter the address of your own server. It may be in your home network or tailnet.")
                }
                Section {
                    SecureField("Access token", text: $token, prompt: Text(settings.hasToken ? "Leave empty to keep it" : "Only if the server wants one"))
                    if settings.hasToken { Toggle("Remove the token", isOn: $removesToken).tint(AcornColor.moss) }
                } footer: {
                    Text("Acorn keeps the token encrypted and never shows it again. It goes only to this server: enter it again when you change the address.")
                }
                if let error { Section { ErrorMessageView(error) } }
            }
            .formStyle(.grouped)
        }
        .onAppear { server = settings.server }
    }

    private func save() {
        saving = true
        let token = token.trimmingCharacters(in: .whitespacesAndNewlines)
        Task {
            do {
                saved(try await store.api.setNtfy(NtfyInput(server: server, token: token.isEmpty ? (removesToken ? "" : nil) : token)))
                dismiss()
            } catch { self.error = AcornError.from(error) }
            saving = false
        }
    }
}

