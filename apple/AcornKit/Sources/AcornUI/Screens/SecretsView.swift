import SwiftUI

/// The secrets vault: names and hints only; values are write-only.
public struct SecretsView: View {
    var botId: String?
    var embedded: Bool
    @Environment(AcornStore.self) private var store
    @State private var editing: SecretEditRequest?

    struct SecretEditRequest: Identifiable {
        var secret: Secret?
        var id: String { secret?.id ?? "new" }
    }

    public init(botId: String? = nil, embedded: Bool = false) {
        self.botId = botId
        self.embedded = embedded || botId != nil
    }

    public var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: PageMetrics.spacing) {
                if !embedded {
                    if PageMetrics.showsDisplayTitle {
                        PageHeader("Secrets") {
                            // While there are none, the button stands below, with the explanation.
                            if !store.secrets.isEmpty {
                                Button { editing = SecretEditRequest(secret: nil) } label: { Label("New Secret", systemImage: "plus") }
                                    .buttonStyle(.acornPrimary(small: true))
                            }
                        }
                    }
                    HStack(alignment: .top, spacing: 10) {
                        Image(systemName: "lock.shield.fill").font(.system(size: 18)).foregroundStyle(AcornColor.moss)
                        Text("Values are encrypted on the server and never sent to a model. Bots use them by name, like `{{secret:GITHUB_TOKEN}}`, or with `acorn secret run`.")
                            .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                    }
                    .padding(12)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(AcornColor.moss.opacity(0.07), in: RoundedRectangle(cornerRadius: Radius.m, style: .continuous))
                }
                let list = botId.map { id in store.secrets.filter { $0.botIds == nil || $0.botIds!.contains(id) } } ?? store.secrets
                if list.isEmpty {
                    EmptyStateView(symbol: "key", title: "No secrets yet", message: "Add API keys, passwords and tokens your bots may use.") {
                        Button("New Secret") { editing = SecretEditRequest(secret: nil) }.buttonStyle(.acornPrimary(small: true))
                    }
                    .frame(minHeight: 280)
                } else {
                    VStack(spacing: 0) {
                        ForEach(Array(list.enumerated()), id: \.element.id) { idx, s in
                            if idx > 0 { RowDivider(inset: 52) }
                            Button { editing = SecretEditRequest(secret: s) } label: { SecretRow(secret: s) }.buttonStyle(.acornRow)
                        }
                    }
                    .acornSurface()
                    // Settings (iPhone list, Mac Settings window) embeds this view without the
                    // page header, so it needs its own way to add a secret.
                    if embedded && botId == nil {
                        Button { editing = SecretEditRequest(secret: nil) } label: { Label("New Secret", systemImage: "plus") }
                            .buttonStyle(.acornSecondary(small: true))
                        Text("Values are encrypted on the server and never sent to a model. Bots use them by name, like `{{secret:GITHUB_TOKEN}}`.")
                            .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                    }
                }
            }
            .padding(.horizontal, embedded ? 0 : PageMetrics.horizontal)
            .padding(.vertical, embedded ? 0 : PageMetrics.vertical)
            .frame(maxWidth: 760)
            .frame(maxWidth: .infinity)
        }
        .scrollDisabled(embedded)
        .background(embedded ? .clear : AcornColor.canvas)
        .task { await store.refreshSecrets() }
        .refreshable { await store.refreshSecrets() }
        .sheet(item: $editing) { req in SecretEditor(secret: req.secret) }
        .navigationTitle("Secrets")
        #if os(iOS)
        .toolbar {
            if !embedded {
                ToolbarItem(placement: .primaryAction) {
                    Button { editing = SecretEditRequest(secret: nil) } label: { Label("New Secret", systemImage: "plus") }
                }
            }
        }
        #endif
    }
}

struct SecretRow: View {
    var secret: Secret
    @Environment(AcornStore.self) private var store

    var body: some View {
        HStack(spacing: 12) {
            SymbolTile("key.fill", tint: AcornColor.amber)
            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: 8) {
                    Text(secret.name).font(.acornMono.weight(.semibold)).foregroundStyle(AcornColor.ink)
                    Text(secret.valueHint).font(.acornMono).foregroundStyle(AcornColor.inkTertiary)
                }
                Text(detail).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(1)
            }
            Spacer()
            RowChevron()
        }
        .padding(.horizontal, 12).padding(.vertical, 10)
        .contentShape(Rectangle())
    }

    var detail: String {
        var p: [String] = []
        if !secret.label.isEmpty, secret.label != secret.name { p.append(secret.label) }
        if let ids = secret.botIds { p.append(ids.isEmpty ? "No bots" : ids.compactMap { store.bot($0)?.name }.joined(separator: ", ")) } else { p.append("All bots") }
        if secret.useCount > 0 { p.append("used \(secret.useCount)×") }
        return p.joined(separator: " · ")
    }
}

struct SecretEditor: View {
    var secret: Secret?
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app
    @Environment(\.undoHost) private var undoHost
    @Environment(\.dismiss) private var dismiss
    @State private var name = ""
    @State private var label = ""
    @State private var value = ""
    @State private var description = ""
    @State private var botIds: [String]? = nil
    @State private var saving = false
    @State private var error: AcornError?

    var normalizedName: String {
        name.uppercased().replacingOccurrences(of: " ", with: "_").replacingOccurrences(of: "-", with: "_").filter { $0.isLetter || $0.isNumber || $0 == "_" }
    }

    var body: some View {
        SheetScaffold(secret == nil ? "New Secret" : secret!.name, size: CGSize(width: 500, height: secret == nil ? 440 : 560),
                      confirm: SheetConfirm("Save", disabled: normalizedName.isEmpty || (secret == nil && value.isEmpty) || saving, action: save)) {
            Form {
                Section {
                    TextField("Name", text: $name, prompt: Text("GITHUB_TOKEN"))
                        .font(.acornMono)
                        .autocorrectionDisabled()
                        #if os(iOS)
                        .textInputAutocapitalization(.characters)
                        #endif
                        .disabled(secret != nil)
                    TextField("Label", text: $label, prompt: Text("GitHub personal token"))
                    SecureField(secret == nil ? "Value" : "New value", text: $value, prompt: Text(secret == nil ? "Paste the value" : "Leave empty to keep \(secret!.valueHint)"))
                        .font(.acornMono)
                    FormTextArea("Notes for bots", text: $description, prompt: "Read-only token for the acme org", lines: 1...4)
                } footer: {
                    if !name.isEmpty && normalizedName != name { Text("Saved as \(normalizedName)").font(.acornMono) }
                    else { Text("The value can't be read back, only replaced.") }
                }
                Section("Bots") { BotAccessPicker(botIds: $botIds) }
                if let error { Section { ErrorMessageView(error) } }
                if let secret {
                    Section {
                        LabeledContent("Last used", value: secret.lastUsedAt?.formatted(.relative(presentation: .named)) ?? "Never")
                        Button("Delete Secret", role: .destructive) {
                            Task { do { try await app.delete(.secret(secret), host: undoHost); dismiss() } catch { self.error = AcornError.from(error) } }
                        }
                        .tint(AcornColor.rust)
                    }
                }
            }
            .formStyle(.grouped)
            .onAppear {
                if let s = secret {
                    name = s.name; label = s.label; description = s.description; botIds = s.botIds
                }
            }
        }
    }

    func save() {
        saving = true
        Task {
            do {
                try await store.saveSecret(id: secret?.id, SecretInput(name: normalizedName, label: label, value: value.isEmpty ? nil : value,
                                                                     description: description.isEmpty ? nil : description, botIds: botIds))
                value = ""
                Haptics.success()
                dismiss()
            } catch { self.error = AcornError.from(error) }
            saving = false
        }
    }
}
