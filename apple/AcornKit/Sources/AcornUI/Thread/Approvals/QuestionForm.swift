import SwiftUI
import UniformTypeIdentifiers
#if os(iOS)
import PhotosUI
#endif

/// The answer to a question of a bot: one click for a plain choice, else
/// choices, words and files for each question, sent together.
struct QuestionForm: View {
    var request: ApprovalRequest
    var busy: Bool
    var send: (ApprovalDecisionRequest) -> Void

    @Environment(AcornStore.self) private var store
    @State private var chosen: [String: Set<String>] = [:]
    @State private var texts: [String: String] = [:]
    @State private var files = AnswerFiles()
    @State private var importing = false
    @State private var targeted = false
    #if os(iOS)
    @State private var photos: [PhotosPickerItem] = []
    @State private var choosing = false
    #endif

    private var questions: [AskedQuestion] { request.allQuestions }
    /// One question with one choice: a click on an option is the answer.
    private var isPlain: Bool { questions.count == 1 && !questions[0].multiple }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            ForEach(Array(questions.enumerated()), id: \.element.id) { i, q in
                VStack(alignment: .leading, spacing: 7) {
                    if questions.count > 1 {
                        Text("\(i + 1). \(q.text)").font(.acornCallout.weight(.semibold)).foregroundStyle(AcornColor.ink)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    if q.multiple && !q.text.localizedCaseInsensitiveContains("several") { Text("You can choose several.").font(.acornCaption).foregroundStyle(AcornColor.inkTertiary) }
                    options(q)
                    field(q)
                }
            }
            if !files.items.isEmpty { chips }
            actions
        }
        .fileImporter(isPresented: $importing, allowedContentTypes: [.item], allowsMultipleSelection: true) { result in
            if case .success(let urls) = result { files.add(urls, api: store.api) }
        }
        .dropDestination(for: URL.self) { urls, _ in
            files.add(urls.filter(\.isFileURL), api: store.api)
            return true
        } isTargeted: { targeted = $0 }
        .overlay { if targeted { Color.clear.acornOutline(radius: Radius.m, stroke: AcornColor.accent, lineWidth: 1.5, dash: [5, 4]).padding(-5) } }
        #if os(iOS)
        .photosPicker(isPresented: $choosing, selection: $photos, matching: .images)
        .onChange(of: photos) {
            for p in photos { files.add(photo: p, api: store.api) }
            if !photos.isEmpty { photos = [] }
        }
        #endif
    }

    @ViewBuilder private func options(_ q: AskedQuestion) -> some View {
        if !q.options.isEmpty {
            FlowLayout(spacing: 6) {
                ForEach(q.options) { o in
                    if isPlain {
                        Button { answer(option: o.id) } label: { Text(o.name).multilineTextAlignment(.leading).fixedSize(horizontal: false, vertical: true) }
                            .buttonStyle(.acornSecondary(small: true))
                            .disabled(files.isUploading)
                    } else {
                        let on = chosen[q.id]?.contains(o.id) == true
                        Button { toggle(q, o.id) } label: {
                            Chip(o.name, icon: q.multiple ? (on ? "checkmark.square.fill" : "square") : (on ? "largecircle.fill.circle" : "circle"), isOn: on, wraps: true)
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel(o.name)
                        .accessibilityAddTraits(on ? [.isButton, .isSelected] : .isButton)
                    }
                }
            }
        }
    }

    private func field(_ q: AskedQuestion) -> some View {
        ApprovalField(q.options.isEmpty ? "Type an answer…" : "Or in your own words…",
                      text: Binding(get: { texts[q.id] ?? "" }, set: { texts[q.id] = $0 }), lines: 1...6)
            .onSubmit { if questions.count == 1 { submit() } }
    }

    private var chips: some View {
        FlowLayout(spacing: 6) {
            ForEach(files.items) { f in
                HStack(spacing: 5) {
                    if let error = f.error {
                        Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(AcornColor.rust).help(error.message)
                    } else if f.ref == nil {
                        ProgressView().controlSize(.mini)
                    } else {
                        Image(systemName: FileIcon.symbol(name: f.name, mime: f.ref?.mimeType ?? "", isDir: false)).foregroundStyle(AcornColor.accent)
                    }
                    Text(f.error == nil ? f.name : "\(f.name): \(f.error?.message ?? "")").font(.acornCaption).lineLimit(1).truncationMode(.middle).frame(maxWidth: 220)
                        .fixedSize(horizontal: true, vertical: false)
                    Button { files.items.removeAll { $0.id == f.id } } label: { Image(systemName: "xmark").font(.system(size: 9, weight: .bold)) }
                        .buttonStyle(.plain).foregroundStyle(AcornColor.inkTertiary)
                        .accessibilityLabel("Remove \(f.name)")
                }
                .padding(.horizontal, 9).padding(.vertical, 5)
                .acornPill()
            }
        }
    }

    private var actions: some View {
        HStack(spacing: 8) {
            Button { submit() } label: {
                HStack(spacing: 5) {
                    if busy { ProgressView().controlSize(.mini) }
                    Text("Send")
                }
            }
            .buttonStyle(.acornPrimary(small: true))
            .disabled(!canSend)
            #if os(iOS)
            Menu {
                // Not a PhotosPicker here: the menu closes and takes the picker with it.
                Button("Photos", systemImage: "photo") { choosing = true }
                Button("Files", systemImage: "folder") { importing = true }
            } label: { Image(systemName: "paperclip") }
                .buttonStyle(.acornIcon(size: 30))
                .accessibilityLabel("Add files or photos")
            #else
            Button { importing = true } label: { Image(systemName: "paperclip") }
                .buttonStyle(.acornIcon(size: 26))
                .help("Add files or pictures, or drop them here")
                .accessibilityLabel("Add files or pictures")
            #endif
            Spacer(minLength: 0)
            Button("Dismiss") { send(.init(.deny)) }
                .buttonStyle(.plain).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                .help("Go on without an answer")
        }
    }

    private func text(_ q: AskedQuestion) -> String? {
        let t = (texts[q.id] ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return t.isEmpty ? nil : t
    }

    private var canSend: Bool {
        guard !files.isUploading, !files.hasError else { return false }
        return !files.refs.isEmpty || questions.contains { text($0) != nil || chosen[$0.id]?.isEmpty == false }
    }

    private func toggle(_ q: AskedQuestion, _ id: String) {
        var set = chosen[q.id] ?? []
        if set.contains(id) { set.remove(id) } else { set = q.multiple ? set.union([id]) : [id] }
        chosen[q.id] = set
    }

    private func answer(option: String) {
        var body = ApprovalDecisionRequest(.answer, optionId: option, answer: text(questions[0]))
        body.attachments = files.refs.isEmpty ? nil : files.refs
        send(body)
    }

    private func submit() {
        guard canSend, !busy else { return }
        var body: ApprovalDecisionRequest
        if request.questions.isEmpty {
            body = ApprovalDecisionRequest(.answer, answer: text(questions[0]))
        } else {
            body = ApprovalDecisionRequest(.answer)
            body.answers = questions.compactMap { q in
                // In the order of the options, not of the clicks.
                let ids = q.options.map(\.id).filter { chosen[q.id]?.contains($0) == true }
                let t = text(q)
                return ids.isEmpty && t == nil ? nil : QuestionAnswer(questionId: q.id, optionIds: ids.isEmpty ? nil : ids, text: t)
            }
        }
        body.attachments = files.refs.isEmpty ? nil : files.refs
        send(body)
    }
}

/// A file being added to an answer.
struct PendingAttachment: Identifiable, Equatable {
    var id = UUID()
    var name: String
    var ref: AttachmentRef?
    var error: AcornError?
}

/// Files added to an answer; each is uploaded at once.
@MainActor @Observable final class AnswerFiles {
    var items: [PendingAttachment] = []

    var refs: [AttachmentRef] { items.compactMap(\.ref) }
    var isUploading: Bool { items.contains { $0.ref == nil && $0.error == nil } }
    var hasError: Bool { items.contains { $0.error != nil } }

    func add(_ urls: [URL], api: APIClient) {
        for url in urls {
            upload(name: url.lastPathComponent, api: api) {
                let scoped = url.startAccessingSecurityScopedResource()
                defer { if scoped { url.stopAccessingSecurityScopedResource() } }
                return (try Data(contentsOf: url), UTType(filenameExtension: url.pathExtension)?.preferredMIMEType ?? "application/octet-stream")
            }
        }
    }

    #if os(iOS)
    func add(photo: PhotosPickerItem, api: APIClient) {
        upload(name: "Photo.jpg", api: api) {
            guard let data = try await photo.loadTransferable(type: Data.self) else { throw AcornError(code: "photo", message: "Couldn't read that photo.") }
            return (UIImage(data: data)?.jpegData(compressionQuality: 0.85) ?? data, "image/jpeg")
        }
    }
    #endif

    private func upload(name: String, api: APIClient, _ load: @escaping () async throws -> (Data, String)) {
        let pending = PendingAttachment(name: name)
        items.append(pending)
        Task {
            do {
                let (data, mime) = try await load()
                let ref = try await api.upload(fileName: name, mimeType: mime, data: data)
                if let i = items.firstIndex(where: { $0.id == pending.id }) { items[i].ref = ref }
            } catch {
                if let i = items.firstIndex(where: { $0.id == pending.id }) { items[i].error = AcornError.from(error) }
            }
        }
    }
}
