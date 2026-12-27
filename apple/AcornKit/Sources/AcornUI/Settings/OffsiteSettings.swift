import SwiftUI

/// Settings › Backups › Copies in another place: where the copies of
/// the backups go, and how that works.
struct OffsiteGroup: View {
    var status: OffsiteStatus
    var overview: BackupOverview
    @Environment(AcornStore.self) private var store
    @State private var error: AcornError?
    @State private var edits = false
    @State private var lists = false
    @State private var asksForKey = false

    static let note = String(localized: "Encrypted with your password before leaving the server and verified after upload.")

    var body: some View {
        SettingsGroup(String(localized: "Offsite backups")) {
            if status.isSetUp { ready } else { empty }
            if let error { RowDivider(); ErrorMessageView(error).groupRow(vertical: Space.m) }
        }
        .animation(Motion.standard, value: status)
        .sheet(isPresented: $edits) { OffsiteSetupSheet(status: status) }
        .sheet(isPresented: $lists) { OffsiteCopiesSheet() }
    }

    private var empty: some View {
        SettingsRow(title: String(localized: "Copy backups offsite"), subtitle: String(localized: "Upload to an SFTP server or S3 cloud storage, encrypted with your password.")) {
            Button("Set Up…") { edits = true }.buttonStyle(.acornSecondary(small: true)).keepsOneLine().accessibilityIdentifier("offsite.setup")
        }
    }

    @ViewBuilder private var ready: some View {
        SettingsRow(icon: symbol, iconTint: tint, title: title, subtitle: detail) {
            Button(status.needsAttention ? "Try Again" : "Copy Now") { run { try await store.api.copyOffsite() } }
                .buttonStyle(.acornSecondary(small: true))
                .disabled(overview.job != nil || !status.on)
                .accessibilityIdentifier("offsite.copy")
        }
        if status.code == "host_key_changed" {
            RowDivider()
            SettingsRow(title: String(localized: "Remote host key changed"), subtitle: String(localized: "Previous key: \(status.hostKey ?? "")")) {
                Button("Trust Key…") { asksForKey = true }.buttonStyle(.acornSecondary(small: true))
                    .confirmationDialog("Trust new host key for \(status.host)?", isPresented: $asksForKey, titleVisibility: .visible) {
                        Button("Trust & Retry") {
                            run {
                                store.setBackups(try await store.api.saveOffsite(OffsitePatch(forgetHostKey: true)))
                                return try await store.api.copyOffsite()
                            }
                        }
                    } message: {
                        Text("The host key changed. Expected after a server reinstall. Otherwise, it could indicate interception. Don’t trust unless you’re sure.")
                    }
            }
        }
        if status.on, overview.settings.every == .off {
            RowDivider()
            SettingsRow(title: String(localized: "Automatic backups are off"), subtitle: String(localized: "Backups you make yourself are not uploaded.")) {
                Button("Back Up Daily") {
                    var next = overview.settings
                    next.every = .daily
                    run { try await store.api.saveBackupSettings(next) }
                }
                .buttonStyle(.acornSecondary(small: true))
            }
        }
        RowDivider()
        SettingsRow(title: String(localized: "Upload automatic backups")) {
            Toggle("Upload automatic backups", isOn: Binding(get: { status.on }, set: { v in run { try await store.api.saveOffsite(OffsitePatch(on: v)) } }))
                .labelsHidden().tint(AcornColor.moss)
                .accessibilityIdentifier("offsite.on")
        }
        RowDivider()
        SettingsRow(title: String(localized: "Destination"), subtitle: status.place + (status.folder.isEmpty ? "" : " · \(status.folder)")) {
            Button("Change…") { edits = true }.buttonStyle(.acornSecondary(small: true)).accessibilityIdentifier("offsite.change")
        }
        RowDivider()
        SettingsRow(title: String(localized: "Keep")) {
            PopUpPicker(String(localized: "Keep"), selection: Binding(get: { status.keep }, set: { v in run { try await store.api.saveOffsite(OffsitePatch(keep: v)) } })) {
                ForEach(Set([3, 7, 14, 30, 60, 90, 180, 365, status.keep]).sorted(), id: \.self) { Text(BackupSettingsView.count($0)).tag($0) }
            }
        }
        RowDivider()
        SettingsRow(title: String(localized: "Restore from offsite"), subtitle: fetched) {
            Button("Browse…") { lists = true }.buttonStyle(.acornSecondary(small: true))
                .disabled(overview.job != nil)
                .accessibilityIdentifier("offsite.list")
        }
    }

    private var symbol: String {
        switch status.state {
        case .failed, .late: "externaldrive.badge.xmark"
        case .ok: "externaldrive.badge.checkmark"
        case .off, .waiting: "externaldrive.connected.to.line.below"
        }
    }

    private var tint: Color {
        switch status.state {
        case .failed, .late: AcornColor.rust
        case .ok: AcornColor.moss
        case .off: AcornColor.inkTertiary
        case .waiting: AcornColor.accent
        }
    }

    private var title: String {
        let last = status.lastOkAt.map { $0.timeIntervalSinceNow > -60 ? String(localized: "Last copy just now") : String(localized: "Last copy \($0.formatted(.relative(presentation: .named)))") }
        return switch status.state {
        case .failed: String(localized: "Last upload failed")
        case .late: String(localized: "No backup uploaded for days")
        case .off: String(localized: "Off")
        case .waiting: String(localized: "No uploads yet")
        case .ok: last ?? String(localized: "Copied")
        }
    }

    private var detail: String {
        switch status.state {
        case .failed, .late:
            var parts = [status.message, status.hint].compactMap(\.self)
            if status.on, status.state == .failed { parts.append(String(localized: "Retries hourly.")) }
            if let at = status.lastOkAt { parts.append(String(localized: "Last succeeded: \(at.formatted(date: .abbreviated, time: .shortened)).")) }
            return parts.joined(separator: " ")
        case .off: return String(localized: "Automatic uploads paused.")
        case .waiting: return String(localized: "Next automatic backup will be uploaded.")
        case .ok: return status.message ?? status.lastOkAt.map { $0.formatted(date: .abbreviated, time: .shortened) } ?? ""
        }
    }

    private var fetched: String {
        guard let f = status.fetched, f.at > .now.addingTimeInterval(-86_400) else { return String(localized: "Download a remote backup to this server. Nothing changes until you restore it.") }
        return f.message
    }

    private func run(_ work: @escaping () async throws -> BackupOverview) {
        error = nil
        Task {
            do { store.setBackups(try await work()) } catch { self.error = AcornError.from(error) }
        }
    }
}

/// Asks where the copies go, tries it, and turns them on.
struct OffsiteSetupSheet: View {
    var status: OffsiteStatus
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @State private var kind = OffsiteStatus.Kind.sftp
    @State private var host = ""
    @State private var port = "22"
    @State private var user = ""
    @State private var signIn = OffsiteStatus.SignIn.password
    @State private var login = ""
    @State private var folder = ""
    @State private var endpoint = ""
    @State private var region = ""
    @State private var bucket = ""
    @State private var accessKey = ""
    @State private var password = NewPassword()
    @State private var changesPassword = false
    @State private var working = false
    @State private var works = false
    @State private var leaving: Leaving?
    @State private var error: AcornError?

    /// Steps that wait for a yes: they cost the sign-in of the place in use.
    private struct Leaving {
        var warning: String
        var steps: () async throws -> Void
    }

    /// As it is now on the server: the key and the fingerprint come with the steps.
    private var now: OffsiteStatus { store.backups?.offsite ?? status }
    private var asksPassword: Bool { !now.hasPassword || changesPassword }
    private var hasSavedLogin: Bool { now.hasLogin && now.keepsLogin(with: place) }
    private var hasLogin: Bool { !login.isEmpty || hasSavedLogin }

    private var ready: Bool {
        guard !working, !asksPassword || password.isReady else { return false }
        return switch kind {
        case .sftp: hasServer && (signIn == .key ? now.publicKey != nil : hasLogin)
        case .s3: !endpoint.trimmed.isEmpty && !bucket.trimmed.isEmpty && !accessKey.trimmed.isEmpty && hasLogin
        }
    }
    private var hasServer: Bool { !host.trimmed.isEmpty && !user.trimmed.isEmpty && Int(port.trimmed) != nil }

    var body: some View {
        SheetScaffold(String(localized: "Offsite Backups"), size: CGSize(width: 540, height: 620), cancelTitle: works ? nil : String(localized: "Cancel"),
                      confirm: works ? SheetConfirm(String(localized: "Done")) { dismiss() } : SheetConfirm(working ? String(localized: "Testing…") : String(localized: "Test & Turn On"), disabled: !ready, action: save)) {
            if works { done } else { form }
        }
        .interactiveDismissDisabled(working)
        .onAppear(perform: fill)
        .alert("Leave \(now.place)?", isPresented: Binding(get: { leaving != nil }, set: { if !$0 { leaving = nil } }), presenting: leaving) { l in
            Button("Continue", role: .destructive) { work(l.steps) }
            Button("Cancel", role: .cancel) {}
        } message: { Text($0.warning) }
    }

    private var form: some View {
        Form {
            Section {
                SegmentedChoice(String(localized: "Kind"), selection: $kind, options: OffsiteStatus.Kind.allCases, showsTitle: true) { $0 == .sftp ? "SFTP" : String(localized: "S3 storage") }
            } footer: {
                Text(kind == .sftp ? "Any SSH-accessible server, NAS, or storage box." : "Amazon S3 or S3-compatible storage (Backblaze B2, Cloudflare R2, MinIO).")
                    .fixedSize(horizontal: false, vertical: true)
            }
            if kind == .sftp { sftp } else { s3 }
            lock
            if let error { Section { ErrorMessageView(error) } }
        }
        .formStyle(.grouped)
        .disabled(working)
    }

    @ViewBuilder private var sftp: some View {
        Section("Server") {
            TextField("Server", text: $host, prompt: Text("nas.local")).codeEntry().accessibilityIdentifier("offsite.host")
            TextField("Port", text: $port, prompt: Text("22")).codeEntry()
            TextField("User", text: $user, prompt: Text("backup")).codeEntry().accessibilityIdentifier("offsite.user")
            TextField("Folder", text: $folder, prompt: Text("acorn-backups")).codeEntry()
        }
        Section {
            SegmentedChoice(String(localized: "Sign in with"), selection: $signIn, options: OffsiteStatus.SignIn.allCases, showsTitle: true) { $0 == .password ? String(localized: "Password") : String(localized: "SSH key") }
            if signIn == .password {
                SecureField("Password", text: $login, prompt: Text(hasSavedLogin ? "Saved" : "Password")).accessibilityIdentifier("offsite.login")
            } else if let line = now.publicKey {
                Text(line).font(.acornMono).foregroundStyle(AcornColor.ink).textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
                    .accessibilityLabel("Public key of this server")
                CopyButton(text: line, title: String(localized: "Copy Key")).buttonStyle(.acornSecondary(small: true))
            } else {
                Button("Generate Key") { makeKey() }.buttonStyle(.acornSecondary(small: true)).disabled(!hasServer || working).accessibilityIdentifier("offsite.key")
            }
        } footer: {
            Text(signIn == .password ? "Stored encrypted in the server vault and never shown again."
                 : now.publicKey == nil ? "Generates an SSH key pair. The private key never leaves the server." : "Add this key to ~/.ssh/authorized_keys on the remote server, then click Test & Turn On.")
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    private var s3: some View {
        Section {
            TextField("Address", text: $endpoint, prompt: Text("https://s3.eu-central-1.amazonaws.com")).codeEntry().accessibilityIdentifier("offsite.endpoint")
            TextField("Region", text: $region, prompt: Text("us-east-1")).codeEntry()
            TextField("Bucket", text: $bucket, prompt: Text("my-backups")).codeEntry().accessibilityIdentifier("offsite.bucket")
            TextField("Folder", text: $folder, prompt: Text("acorn-backups")).codeEntry()
            TextField("Access key", text: $accessKey, prompt: Text("Key ID")).codeEntry()
            SecureField("Secret key", text: $login, prompt: Text(hasSavedLogin ? "Saved" : "Secret key"))
        } header: { Text("Storage") } footer: {
            Text("Requires read, write, list, and delete access to this bucket. Use a scoped key. Provider storage and transfer fees may apply.")
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    private var lock: some View {
        Section {
            if asksPassword {
                NewPasswordFields(password: $password, identifier: "offsite.password")
            } else {
                LabeledContent("Password") {
                    Button("Change…") { withAnimation(Motion.standard) { changesPassword = true } }.buttonStyle(.acornSecondary(small: true))
                }
            }
        } header: { Text("Encryption") } footer: {
            Text(note).foregroundStyle(passwordProblem == nil ? AcornColor.inkSecondary : AcornColor.rust).fixedSize(horizontal: false, vertical: true)
        }
    }

    private var passwordProblem: String? { asksPassword ? password.problem : nil }

    private var note: String {
        if let passwordProblem { return passwordProblem }
        if !asksPassword { return String(localized: "Existing backups keep their original password.") }
        return String(localized: "Store this password off-server. It’s required to decrypt backups and cannot be recovered. To restore from an older server, enter its password.")
    }

    private var done: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                Label("Connected", systemImage: "checkmark.circle.fill").font(.acornHeadline).foregroundStyle(AcornColor.moss)
                Text("Verified read and write access. Automatic backups will now upload to \(now.place).")
                    .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
                if now.kind == .sftp, let key = now.hostKey {
                    VStack(alignment: .leading, spacing: 6) {
                        Text("Remote host key").font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.ink)
                        Text(key).font(.acornMono).foregroundStyle(AcornColor.ink).textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
                        Text("Saved for future connections. Uploads stop if it changes. Verify with ssh-keygen -lf on the remote server.")
                            .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
                    }
                    .padding(Space.m).frame(maxWidth: .infinity, alignment: .leading).acornGroup()
                }
            }
            .padding(24)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
    }

    private func fill() {
        kind = status.kind
        host = status.host
        port = String(status.port == 0 ? 22 : status.port)
        user = status.user
        signIn = status.signIn
        folder = status.folder
        endpoint = status.endpoint
        region = status.region
        bucket = status.bucket
        accessKey = status.accessKey
    }

    /// What the form says about the place.
    private var place: OffsitePatch {
        var p = OffsitePatch()
        p.kind = kind
        p.folder = folder.trimmed
        if kind == .sftp {
            p.host = host.trimmed
            p.port = Int(port.trimmed)
            p.user = user.trimmed
            p.signIn = signIn
        } else {
            p.endpoint = endpoint.trimmed
            p.region = region.trimmed
            p.bucket = bucket.trimmed
            p.accessKey = accessKey.trimmed
        }
        if !login.isEmpty, kind == .s3 || signIn == .password { p.login = login }
        return p
    }

    private func makeKey() {
        let old = now
        ask(old.losesLogin(with: old.keyPatch) ? String(localized: "Generating a key clears the saved credentials for \(old.place). Offsite backups stay paused until the new destination works or you re-enter them.") : nil) { try await store.makeOffsiteKey(from: old, form: place) }
    }

    private func save() {
        guard ready else { return }
        let old = now
        ask(old.losesLogin(with: place) ? String(localized: "Clears the saved credentials for \(old.place). If the new destination fails, you’ll need to re-enter them.") : nil) {
            try await store.moveOffsite(from: old, to: place, password: asksPassword ? password.text : nil)
            Haptics.success()
            withAnimation(Motion.page) { works = true }
        }
    }

    /// Does the steps, after a yes when they cost the saved sign-in.
    private func ask(_ warning: String?, _ steps: @escaping () async throws -> Void) {
        if let warning { leaving = Leaving(warning: warning, steps: steps) } else { work(steps) }
    }

    private func work(_ steps: @escaping () async throws -> Void) {
        working = true
        error = nil
        Task {
            do { try await steps() } catch { self.error = AcornError.from(error) }
            working = false
        }
    }
}

/// The files in the other place, to get one back.
struct OffsiteCopiesSheet: View {
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @State private var copies: [OffsiteCopy]?
    @State private var error: AcornError?
    /// The copy that the server is asked for.
    @State private var getting: String?
    @State private var failed: (name: String, error: AcornError)?

    init(copies: [OffsiteCopy]? = nil) { _copies = State(initialValue: copies) }

    var body: some View {
        SheetScaffold(String(localized: "Offsite Backups"), size: CGSize(width: 520, height: 520), cancelTitle: String(localized: "Close")) {
            ScrollView {
                VStack(alignment: .leading, spacing: Space.l) {
                    if let error { ErrorMessageView(error) { Task { await load() } } }
                    if let copies {
                        if copies.isEmpty {
                            EmptyStateView(symbol: "externaldrive", title: String(localized: "No remote backups"), message: String(localized: "The next automatic backup will upload here, or click Copy Now."))
                        } else {
                            SettingsGroup(footer: String(localized: "Downloads the backup to this server so you can restore it from the Backups list.")) {
                                ForEach(Array(copies.enumerated()), id: \.element.id) { i, c in
                                    if i > 0 { RowDivider() }
                                    row(c)
                                }
                            }
                        }
                    } else if error == nil {
                        SkeletonRows(count: 4, avatar: false)
                    }
                }
                .padding(24)
                .frame(maxWidth: .infinity, alignment: .leading)
            }
        }
        .task { if copies == nil { await load() } }
    }

    @ViewBuilder private func row(_ c: OffsiteCopy) -> some View {
        SettingsRow(title: c.createdAt.formatted(date: .abbreviated, time: .shortened),
                    subtitle: BackupSettingsView.size(c.size) + (c.own ? "" : " · " + String(localized: "from another server"))) {
            if getting == c.name { ProgressView().controlSize(.small) } else {
                Button("Fetch") { get(c) }.buttonStyle(.acornSecondary(small: true)).disabled(getting != nil)
                    .accessibilityLabel("Get the copy of \(c.createdAt.formatted(date: .abbreviated, time: .shortened))")
            }
        }
        if let failed, failed.name == c.name { ErrorMessageView(failed.error) { get(c) }.groupRow(vertical: Space.s) }
    }

    private func load() async {
        error = nil
        do { copies = try await store.api.offsiteCopies() } catch { self.error = AcornError.from(error) }
    }

    private func get(_ c: OffsiteCopy) {
        guard getting == nil else { return }
        getting = c.name
        failed = nil
        Task {
            do {
                store.setBackups(try await store.api.fetchOffsite(c.name))
                dismiss()
            } catch { failed = (c.name, AcornError.from(error)) }
            getting = nil
        }
    }
}

private extension View {
    /// Names, addresses and keys: nothing corrects them.
    func codeEntry() -> some View {
        autocorrectionDisabled()
            #if os(iOS)
            .textInputAutocapitalization(.never)
            #endif
    }
}
