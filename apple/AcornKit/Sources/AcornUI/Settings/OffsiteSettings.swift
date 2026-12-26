import SwiftUI

/// Settings › Backup & Storage › Copy to another place: where the copies of
/// the backups go, and how that works.
struct OffsiteGroup: View {
    var status: OffsiteStatus
    var overview: BackupOverview
    @Environment(AcornStore.self) private var store
    @State private var error: AcornError?
    @State private var edits = false
    @State private var lists = false
    @State private var asksForKey = false

    static let note = String(localized: "Copies are locked with your password before they leave the server, so nobody at the other place can read them. Acorn reads each copy back and compares it.")

    var body: some View {
        SettingsGroup(String(localized: "Copy to another place"), footer: status.isSetUp ? Self.note : String(localized: "Backups lie on the same disk as the server. A copy in another place is still there if the disk breaks.") + " " + Self.note) {
            if status.isSetUp { ready } else { empty }
            if let error { RowDivider(); ErrorMessageView(error).groupRow(vertical: Space.m) }
        }
        .animation(Motion.standard, value: status)
        .sheet(isPresented: $edits) { OffsiteSetupSheet(status: status) }
        .sheet(isPresented: $lists) { OffsiteCopiesSheet() }
    }

    private var empty: some View {
        SettingsRow(icon: "externaldrive.connected.to.line.below", title: String(localized: "No other place yet"), subtitle: String(localized: "Another computer over SFTP, or storage like Amazon S3, Backblaze B2 or MinIO.")) {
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
            SettingsRow(title: String(localized: "The other server shows a new key"), subtitle: String(localized: "Known until now: \(status.hostKey ?? "")")) {
                Button("Trust It…") { asksForKey = true }.buttonStyle(.acornSecondary(small: true))
                    .confirmationDialog("Trust the new key of \(status.host)?", isPresented: $asksForKey, titleVisibility: .visible) {
                        Button("Trust It and Try Again") {
                            run {
                                store.setBackups(try await store.api.saveOffsite(OffsitePatch(forgetHostKey: true)))
                                return try await store.api.copyOffsite()
                            }
                        }
                    } message: {
                        Text("The server there shows another key than before. That is normal after it was set up again. If it was not, somebody may be in between: do not trust it.")
                    }
            }
        }
        if status.on, overview.settings.every == .off {
            RowDivider()
            SettingsRow(title: String(localized: "Automatic backups are off"), subtitle: String(localized: "Only automatic backups are copied by themselves.")) {
                Button("Back Up Daily") {
                    var next = overview.settings
                    next.every = .daily
                    run { try await store.api.saveBackupSettings(next) }
                }
                .buttonStyle(.acornSecondary(small: true))
            }
        }
        RowDivider()
        SettingsRow(title: String(localized: "Copy automatic backups")) {
            Toggle("Copy automatic backups", isOn: Binding(get: { status.on }, set: { v in run { try await store.api.saveOffsite(OffsitePatch(on: v)) } }))
                .labelsHidden().tint(AcornColor.moss)
                .accessibilityIdentifier("offsite.on")
        }
        RowDivider()
        SettingsRow(title: String(localized: "Place"), subtitle: status.place + (status.folder.isEmpty ? "" : " · \(status.folder)")) {
            Button("Change…") { edits = true }.buttonStyle(.acornSecondary(small: true)).accessibilityIdentifier("offsite.change")
        }
        RowDivider()
        SettingsRow(title: String(localized: "Keep"), subtitle: String(localized: "Older copies that this server made are deleted there. Other files stay.")) {
            PopUpPicker(String(localized: "Keep"), selection: Binding(get: { status.keep }, set: { v in run { try await store.api.saveOffsite(OffsitePatch(keep: v)) } })) {
                ForEach(Set([3, 7, 14, 30, 60, 90, 180, 365, status.keep]).sorted(), id: \.self) { Text(BackupSettingsView.count($0)).tag($0) }
            }
        }
        RowDivider()
        SettingsRow(title: String(localized: "Restore from there"), subtitle: fetched) {
            Button("Show Copies…") { lists = true }.buttonStyle(.acornSecondary(small: true))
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
        case .failed: String(localized: "The last copy did not work")
        case .late: String(localized: "No copy for days")
        case .off: String(localized: "Off")
        case .waiting: String(localized: "No copy yet")
        case .ok: last ?? String(localized: "Copied")
        }
    }

    private var detail: String {
        switch status.state {
        case .failed, .late:
            var parts = [status.message, status.hint].compactMap(\.self)
            if status.on, status.state == .failed { parts.append(String(localized: "Acorn tries again every hour.")) }
            if let at = status.lastOkAt { parts.append(String(localized: "Last copy that worked: \(at.formatted(date: .abbreviated, time: .shortened)).")) }
            return parts.joined(separator: " ")
        case .off: return String(localized: "Nothing is copied by itself.")
        case .waiting: return String(localized: "The next automatic backup is copied.")
        case .ok: return status.message ?? status.lastOkAt.map { $0.formatted(date: .abbreviated, time: .shortened) } ?? ""
        }
    }

    private var fetched: String {
        guard let f = status.fetched, f.at > .now.addingTimeInterval(-86_400) else { return String(localized: "Get a copy back to this server. Nothing changes until you restore it.") }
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
        SheetScaffold(String(localized: "Copy to Another Place"), size: CGSize(width: 540, height: 620), cancelTitle: works ? nil : String(localized: "Cancel"),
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
                Text(kind == .sftp ? "Any computer you reach over SSH: a NAS, another server, a storage box." : "Amazon S3 and storage that works like it, such as Backblaze B2, Cloudflare R2 or MinIO.")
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
            SegmentedChoice(String(localized: "Sign in with"), selection: $signIn, options: OffsiteStatus.SignIn.allCases, showsTitle: true) { $0 == .password ? String(localized: "A password") : String(localized: "A key") }
            if signIn == .password {
                SecureField("Password of the user", text: $login, prompt: Text(hasSavedLogin ? "Saved" : "Password")).accessibilityIdentifier("offsite.login")
            } else if let line = now.publicKey {
                Text(line).font(.acornMono).foregroundStyle(AcornColor.ink).textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
                    .accessibilityLabel("Public key of this server")
                CopyButton(text: line, title: String(localized: "Copy Key")).buttonStyle(.acornSecondary(small: true))
            } else {
                Button("Make a Key") { makeKey() }.buttonStyle(.acornSecondary(small: true)).disabled(!hasServer || working).accessibilityIdentifier("offsite.key")
            }
        } footer: {
            Text(signIn == .password ? "It is kept in the vault of this server and never shown again."
                 : now.publicKey == nil ? "Acorn makes a key for this server. Its secret half never leaves the server." : "Add this line to ~/.ssh/authorized_keys of the user on the other server. Then press Test & Turn On.")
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
            Text("The key needs to read, write, list and delete in this bucket. Use one that can do nothing else. Your storage provider may charge for space and traffic.")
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
        } header: { Text("Lock the copies") } footer: {
            Text(note).foregroundStyle(passwordProblem == nil ? AcornColor.inkSecondary : AcornColor.rust).fixedSize(horizontal: false, vertical: true)
        }
    }

    private var passwordProblem: String? { asksPassword ? password.problem : nil }

    private var note: String {
        if let passwordProblem { return passwordProblem }
        if !asksPassword { return String(localized: "Older copies keep the password they were made with.") }
        return String(localized: "Write it down outside of this server. If the server is gone, you need it to open the copies, and nobody can find it again. To restore copies of an earlier server, enter the password you used there.")
    }

    private var done: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                Label("It works", systemImage: "checkmark.circle.fill").font(.acornHeadline).foregroundStyle(AcornColor.moss)
                Text("Acorn signed in, wrote a small file, read it back and removed it. From now on, each automatic backup is copied to \(now.place).")
                    .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
                if now.kind == .sftp, let key = now.hostKey {
                    VStack(alignment: .leading, spacing: 6) {
                        Text("Key of the other server").font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.ink)
                        Text(key).font(.acornMono).foregroundStyle(AcornColor.ink).textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
                        Text("Acorn remembers this key and stops if the server shows another one. To be sure, compare it with what ssh-keygen -lf prints there.")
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
        ask(old.losesLogin(with: old.keyPatch) ? String(localized: "To make a key, the server forgets the sign-in for \(old.place). The copies are off until the new place works or you enter the sign-in again.") : nil) { try await store.makeOffsiteKey(from: old, form: place) }
    }

    private func save() {
        guard ready else { return }
        let old = now
        ask(old.losesLogin(with: place) ? String(localized: "The server forgets the sign-in for \(old.place). If the new place does not work, you have to enter it again.") : nil) {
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
        SheetScaffold(String(localized: "Copies in the Other Place"), size: CGSize(width: 520, height: 520), cancelTitle: String(localized: "Close")) {
            ScrollView {
                VStack(alignment: .leading, spacing: Space.l) {
                    if let error { ErrorMessageView(error) { Task { await load() } } }
                    if let copies {
                        if copies.isEmpty {
                            EmptyStateView(symbol: "externaldrive", title: String(localized: "No copies there"), message: String(localized: "The next automatic backup is copied. You can also press Copy Now."))
                        } else {
                            SettingsGroup(footer: String(localized: "Get brings the copy to the list of backups on this server. There you choose Restore.")) {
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
                    subtitle: BackupSettingsView.size(c.size) + (c.own ? "" : " · " + String(localized: "made by another server"))) {
            if getting == c.name { ProgressView().controlSize(.small) } else {
                Button("Get") { get(c) }.buttonStyle(.acornSecondary(small: true)).disabled(getting != nil)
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
