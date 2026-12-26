import SwiftUI

extension FeedbackReport.About {
    /// This app on this device.
    @MainActor static func current(server: String?) -> Self {
        .init(version: "\(DeviceFacts.appVersion) (\(DeviceFacts.build))", system: "\(DeviceFacts.systemName) \(DeviceFacts.systemVersion)", device: AuthKind.device, server: server)
    }
}

/// Settings › Server & Devices › Diagnostics.
struct DiagnosticsGroup: View {
    @Environment(AcornStore.self) private var store
    @State private var detailed: Bool?
    @State private var error: AcornError?
    @State private var saves = false

    init(detailed: Bool? = nil) { _detailed = State(initialValue: detailed) }

    var body: some View {
        SettingsGroup(String(localized: "Diagnostics"), footer: String(localized: "A text that helps to find a fault. You see all of it before you save it. It has no chats, names, addresses or secrets.")) {
            SettingsRow(icon: "doc.text.magnifyingglass", title: String(localized: "Save diagnostics"), subtitle: String(localized: "Versions, checks and the last lines of the log")) {
                Button("Save…") { saves = true }.buttonStyle(.acornSecondary(small: true))
                    .accessibilityLabel("Save diagnostics").accessibilityIdentifier("diagnostics.save")
            }
            if let detailed {
                RowDivider(inset: 52)
                SettingsRow(icon: "list.bullet.rectangle", title: String(localized: "Detailed log"), subtitle: String(localized: "Also writes down every request, until the server starts again")) {
                    Toggle("Detailed log", isOn: Binding(get: { detailed }, set: { set($0) })).labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
                        .disabled(store.streamState != .connected)
                }
            }
            if let error { RowDivider(); ErrorMessageView(error).groupRow(vertical: Space.m) }
        }
        .task(id: store.streamState == .connected) {
            guard store.streamState == .connected else { return }
            do { detailed = try await store.api.detailedLog(); error = nil } catch { if !Task.isCancelled { self.error = AcornError.from(error) } }
        }
        .sheet(isPresented: $saves) { DiagnosticsSheet() }
    }

    private func set(_ on: Bool) {
        let before = detailed
        detailed = on
        error = nil
        Task {
            do { detailed = try await store.api.setDetailedLog(on) } catch {
                detailed = before
                self.error = AcornError.from(error)
            }
        }
    }
}

/// The whole text, before it is saved or goes into a feedback.
struct DiagnosticsSheet: View {
    /// nil: it is saved as a file.
    var add: ((String) -> Void)?
    @Environment(AppModel.self) private var app
    @Environment(\.dismiss) private var dismiss
    @State private var text: String?
    @State private var error: AcornError?
    /// A text that was added before is only shown.
    private let isAdded: Bool

    init(text: String? = nil, isAdded: Bool = false, add: ((String) -> Void)? = nil) {
        _text = State(initialValue: text)
        self.isAdded = isAdded
        self.add = add
    }

    var body: some View {
        SheetScaffold(String(localized: "Diagnostics"), size: CGSize(width: 640, height: 560), cancelTitle: isAdded ? nil : String(localized: "Cancel"), confirm: confirm) {
            if let text { page(text) } else {
                VStack(spacing: Space.m) {
                    ProgressView()
                    Text("Asking the server…").font(.acornBody).foregroundStyle(AcornColor.inkSecondary)
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .accessibilityElement(children: .combine)
            }
        }
        .task {
            guard text == nil else { return }
            let store = app.root.store
            let server = await store?.api.diagnostics() ?? .silent(code: "no server")
            text = Diagnostics.text(app: .current(server: store?.serverInfo?.version), server: server, unread: UnreadParts.list)
        }
    }

    private var confirm: SheetConfirm {
        if isAdded { return SheetConfirm(String(localized: "Done")) { dismiss() } }
        return SheetConfirm(add == nil ? String(localized: "Save…") : String(localized: "Add"), disabled: text == nil) {
            guard let text else { return }
            if let add { add(text); dismiss() } else { save(text) }
        }
    }

    private func page(_ text: String) -> some View {
        ScrollView {
            VStack(alignment: .leading, spacing: Space.m) {
                HStack(alignment: .firstTextBaseline, spacing: Space.m) {
                    Text("This is all of it. Read it first: an error of another program can hold a word that Acorn does not know.")
                        .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
                    Spacer(minLength: 0)
                    Button("Copy") { Clipboard.copy(text); Haptics.success() }.buttonStyle(.acornSecondary(small: true)).accessibilityLabel("Copy the diagnostics")
                }
                if let error { ErrorMessageView(error) }
                // Line by line: one text of this length is too tall to be drawn on an iPhone.
                LazyVStack(alignment: .leading, spacing: 2) {
                    ForEach(Array(text.split(separator: "\n", omittingEmptySubsequences: false).enumerated()), id: \.offset) { _, line in
                        let isTitle = !line.isEmpty && !line.hasPrefix(" ")
                        Text(line.isEmpty ? " " : line).font(isTitle ? .acornMono.weight(.semibold) : .acornMono)
                            .foregroundStyle(isTitle ? AcornColor.ink : AcornColor.inkSecondary)
                            .fixedSize(horizontal: false, vertical: true)
                            .accessibilityAddTraits(isTitle ? .isHeader : [])
                            .accessibilityHidden(line.isEmpty)
                    }
                }
                .textSelection(.enabled)
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(Space.m)
                .acornGroup()
            }
            .padding(24)
        }
    }

    private func save(_ text: String) {
        Task {
            do {
                let day = Date.now.formatted(.iso8601.year().month().day())
                try await FileExport.saveOrShare(FileExport.temporaryFile(Data(text.utf8), name: "Acorn Diagnostics \(day).txt"))
                #if os(macOS)
                // Only now: without a server nothing else could say that it failed.
                dismiss()
                #endif
            } catch { self.error = AcornError.from(error) }
        }
    }
}
