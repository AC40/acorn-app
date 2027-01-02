import SwiftUI
import QuickLook
import UniformTypeIdentifiers
#if canImport(UIKit)
import PhotosUI
import UIKit
#else
import AppKit
#endif

@MainActor
@Observable
final class DraftFiles {
    private(set) var list: [DraftFile] = []
    private(set) var uploading: Set<String> = []
    private(set) var problems: [String: AcornError] = [:]
    private(set) var reading = 0
    @ObservationIgnored private var isClosed = false
    @ObservationIgnored var onError: (AcornError) -> Void = { _ in }
    @ObservationIgnored private let staysHereUntilSent: Bool

    init(staysHereUntilSent: Bool = false) { self.staysHereUntilSent = staysHereUntilSent }

    var isEmpty: Bool { list.isEmpty }
    var isInUse: Bool { !isEmpty || reading > 0 }

    func set(_ files: [DraftFile], store: AcornStore) {
        list = files
        problems = [:]
        for f in files { upload(f, store: store) }
    }

    func releaseWithoutDeleting() {
        list = []
        problems = [:]
    }

    func close(discardingIn outbox: Outbox?) {
        isClosed = true
        onError = { _ in }
        outbox?.discard(list)
        releaseWithoutDeleting()
    }

    func whileReading(_ work: @escaping () async -> Void) {
        reading += 1
        Task {
            defer { reading -= 1 }
            await work()
        }
    }

    func remove(_ file: DraftFile, store: AcornStore) {
        list.removeAll { $0.id == file.id }
        problems[file.id] = nil
        uploading.remove(file.id)
        store.outbox.discard([file])
    }

    func add(_ urls: [URL], store: AcornStore) {
        guard !urls.isEmpty else { return }
        whileReading {
            for url in urls {
                do {
                    let file = try await Self.read(url)
                    self.add(name: url.lastPathComponent, mime: file.mime, data: file.data, store: store)
                } catch {
                    self.onError(AcornError.from(error))
                }
            }
        }
    }

    func add(store: AcornStore, _ read: @escaping () async throws -> (name: String, mime: String, data: Data)) {
        whileReading {
            do {
                let f = try await read()
                self.add(name: f.name, mime: f.mime, data: f.data, store: store)
            } catch { self.onError(AcornError.from(error)) }
        }
    }

    @discardableResult
    func add(name: String, mime: String, data: Data, pasted: Bool = false, store: AcornStore) -> DraftFile? {
        guard !isClosed else { return nil }
        do {
            let file = try store.outbox.add(name: name, mimeType: mime, data: data, pasted: pasted)
            list.append(file)
            upload(file, store: store)
            return file
        } catch {
            onError(AcornError(code: "file", message: String(localized: "Couldn't keep “\(name)” on this device."), hint: String(localized: "Check that there is free space, then attach it again.")))
            return nil
        }
    }

    func add(picture png: Data, store: AcornStore) {
        add(name: "Pasted Image.png", mime: "image/png", data: png, store: store)
    }

    func add(longText text: String, store: AcornStore) {
        add(name: LongPaste.name(taken: list.map(\.name)), mime: "text/plain", data: Data(text.utf8), pasted: true, store: store)
    }

    func replace(_ file: DraftFile, name: String, mime: String, data: Data, store: AcornStore) {
        guard let i = list.firstIndex(where: { $0.id == file.id }) else { return }
        do {
            let new = try store.outbox.add(name: name, mimeType: mime, data: data)
            list[i] = new
            problems[file.id] = nil
            store.outbox.discard([file])
            upload(new, store: store)
        } catch {
            onError(AcornError(code: "file", message: String(localized: "Couldn't save the drawing."), hint: String(localized: "Check that there is free space on this device, then try again.")))
        }
    }

    private func upload(_ file: DraftFile, store: AcornStore) {
        guard !staysHereUntilSent, store.outbox.ref(of: file) == nil, !uploading.contains(file.id) else { return }
        uploading.insert(file.id)
        Task {
            do { _ = try await store.outbox.upload(file) } catch {
                let e = AcornError.from(error)
                if list.contains(where: { $0.id == file.id }), !e.canWait, !(error is CancellationError), e.code != "cancelled" { problems[file.id] = e }
            }
            uploading.remove(file.id)
        }
    }

    static func read(_ url: URL) async throws -> (data: Data, mime: String) {
        try await Task.detached(priority: .userInitiated) {
            let scoped = url.startAccessingSecurityScopedResource()
            defer { if scoped { url.stopAccessingSecurityScopedResource() } }
            var isDir: ObjCBool = false
            if FileManager.default.fileExists(atPath: url.path, isDirectory: &isDir), isDir.boolValue {
                throw AcornError(code: "folder", message: String(localized: "“\(url.lastPathComponent)” is a folder."), hint: String(localized: "Attach the files in it, or zip it first."))
            }
            let mime = UTType(filenameExtension: url.pathExtension)?.preferredMIMEType ?? "application/octet-stream"
            do { return (try Data(contentsOf: url), mime) } catch {
                throw AcornError(code: "file", message: String(localized: "Couldn't read “\(url.lastPathComponent)”."), hint: String(localized: "Check that the file is still there and that you may open it."))
            }
        }.value
    }
}

#if os(iOS)
extension PhotosPickerItem {
    func jpeg() async throws -> Data {
        // The library gives HEIC and RAW, which not every model reads: never those under the name of a JPEG.
        guard let data = try await loadTransferable(type: Data.self),
              let jpeg = await Task.detached(operation: { UIImage(data: data)?.jpegData(compressionQuality: 0.85) }).value else {
            throw AcornError(code: "photo", message: String(localized: "Couldn't read that photo."), hint: String(localized: "If it is still in iCloud, open it in Photos first."))
        }
        return jpeg
    }
}
#endif

struct DraftFileRow: View {
    var files: DraftFiles
    var onDraw: ((DraftFile) -> Void)?
    var onText: (DraftFile) -> Void
    @Environment(AcornStore.self) private var store
    @State private var preview: URL?
    static let pictureSide: CGFloat = PlatformTouch.isTouch ? 48 : 56

    private var opens: Bool { onDraw != nil }

    var body: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 8) {
                ForEach(files.list) { f in
                    Group { if f.isImage { picture(f) } else { chip(f) } }
                        .transition(.pop)
                }
                if files.reading > 0 {
                    ProgressView().controlSize(.small).frame(width: 28).accessibilityLabel("Reading files")
                }
            }
            .padding(.top, 5).padding(.trailing, 5)
        }
        .animation(Motion.quick, value: files.list.map(\.id))
        .filePreview($preview)
        .accessibilityIdentifier("composer.files")
    }

    private func picture(_ f: DraftFile) -> some View {
        Group {
            if let onDraw {
                Button { onDraw(f) } label: { thumbnail(f) }
                    .buttonStyle(.plain)
                    .help(help(f, else: String(localized: "Draw on \(f.name), crop it or add text")))
                    .accessibilityLabel("Picture \(f.name)\(state(f))")
                    .accessibilityHint("Opens it to draw on it")
            } else {
                thumbnail(f)
                    .help(help(f, else: f.name))
                    .accessibilityElement(children: .ignore)
                    .accessibilityLabel("Picture \(f.name)\(state(f))")
                    .accessibilityAddTraits(.isImage)
            }
        }
        .overlay(alignment: .topTrailing) {
            Button { files.remove(f, store: store) } label: {
                Image(systemName: "xmark").font(.system(size: 8, weight: .heavy))
                    .foregroundStyle(AcornColor.ink)
                    .frame(width: 17, height: 17)
                    .acornPill(AcornColor.raised, stroke: AcornColor.hairlineStrong)
                    .padding(6).contentShape(Rectangle()).padding(-6)
            }
            .buttonStyle(.plain)
            .offset(x: 5, y: -5)
            .help("Remove")
            .accessibilityLabel("Remove \(f.name)")
        }
        .contextMenu {
            if let onDraw {
                Button("Draw on It…", systemImage: "pencil.tip.crop.circle") { onDraw(f) }
                Button("Quick Look", systemImage: "eye") { show(f) }
                Divider()
            }
            Button("Remove", systemImage: "trash", role: .destructive) { files.remove(f, store: store) }
        }
    }

    private func thumbnail(_ f: DraftFile) -> some View {
        DraftThumbnail(file: f)
            .frame(width: Self.pictureSide, height: Self.pictureSide)
            .overlay {
                if files.problems[f.id] != nil {
                    Image(systemName: "exclamationmark.triangle.fill").font(.system(size: 15)).foregroundStyle(AcornColor.rust)
                } else if files.uploading.contains(f.id) {
                    ProgressView().controlSize(.small)
                }
            }
            .acornClipped(radius: Radius.m, stroke: files.problems[f.id] == nil ? AcornColor.hairline : AcornColor.rust)
            .contentShape(Rectangle())
    }

    private func nameAndSize(_ f: DraftFile) -> some View {
        HStack(spacing: 6) {
            if files.problems[f.id] != nil {
                Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(AcornColor.rust)
            } else if files.uploading.contains(f.id) {
                ProgressView().controlSize(.mini)
            } else {
                Image(systemName: FileIcon.symbol(name: f.name, mime: f.mimeType, isDir: false)).foregroundStyle(AcornColor.accent)
            }
            VStack(alignment: .leading, spacing: 0) {
                Text(f.name).font(.acornCaption.weight(.medium)).foregroundStyle(AcornColor.ink).lineLimit(1).truncationMode(.middle)
                Text(ByteCountFormatter.string(fromByteCount: Int64(f.size), countStyle: .file)).font(.acornMicro).foregroundStyle(AcornColor.inkTertiary)
            }
            .frame(maxWidth: 160, alignment: .leading)
        }
        .contentShape(Rectangle())
    }

    private func chip(_ f: DraftFile) -> some View {
        HStack(spacing: 6) {
            if opens {
                Button { show(f) } label: { nameAndSize(f) }
                    .buttonStyle(.plain)
                    .help(help(f, else: String(localized: "Show \(f.name)")))
                    .accessibilityLabel("File \(f.name)\(state(f))")
            } else {
                nameAndSize(f)
                    .help(help(f, else: f.name))
                    .accessibilityElement(children: .ignore)
                    .accessibilityLabel("File \(f.name)\(state(f))")
            }
            if f.pasted == true {
                Button { onText(f) } label: { Image(systemName: "text.insert") }
                    .buttonStyle(.acornIcon(size: 24))
                    .help("Put it back as text")
                    .accessibilityLabel("Put \(f.name) back as text")
                    .accessibilityIdentifier("composer.pasteBack")
            }
            Button { files.remove(f, store: store) } label: { Image(systemName: "xmark") }
                .buttonStyle(.acornIcon(size: 20))
                .help("Remove")
                .accessibilityLabel("Remove \(f.name)")
        }
        .padding(.leading, 9).padding(.trailing, 5).padding(.vertical, 4)
        .fixedSize()
        .acornSurface(AcornColor.control, radius: Radius.m, stroke: files.problems[f.id] == nil ? AcornColor.hairline : AcornColor.rust)
        .contextMenu {
            if f.pasted == true { Button("Put It Back as Text", systemImage: "text.insert") { onText(f) } }
            if opens { Button("Quick Look", systemImage: "eye") { show(f) } }
            if opens || f.pasted == true { Divider() }
            Button("Remove", systemImage: "trash", role: .destructive) { files.remove(f, store: store) }
        }
    }

    private func state(_ f: DraftFile) -> String {
        if let e = files.problems[f.id] { return String(localized: ", not accepted: \(e.message)") }
        return files.uploading.contains(f.id) ? String(localized: ", uploading") : ""
    }

    private func help(_ f: DraftFile, else text: String) -> String { files.problems[f.id].map { "\($0.message) \($0.hint ?? "")" } ?? text }

    private func show(_ f: DraftFile) {
        Task {
            do { preview = try FileExport.temporaryFile(try await store.bytes(of: f), name: f.name) } catch { store.report(error) }
        }
    }
}

extension AcornStore {
    func bytes(of f: DraftFile) async throws -> Data {
        if let data = outbox.data(of: f) { return data }
        guard let ref = outbox.ref(of: f) else { throw AcornError(code: "file_gone", message: String(localized: "“\(f.name)” is no longer on this device.")) }
        return try await api.download(serverPath: ref.url)
    }
}

struct DraftThumbnail: View {
    var file: DraftFile
    @Environment(AcornStore.self) private var store
    @State private var image: CGImage?
    @State private var failed = false

    var body: some View {
        Color.clear
            .overlay {
                if let image {
                    Image(decorative: image, scale: 1).resizable().scaledToFill()
                } else if failed {
                    Image(systemName: "photo").foregroundStyle(AcornColor.inkTertiary)
                }
            }
            .background(AcornColor.sunken)
            .clipped()
            .task(id: file.id) {
                guard let data = try? await store.bytes(of: file) else { failed = true; return }
                image = await Task.detached { ImageMarkup.decode(data, maxSide: 220) }.value
                failed = image == nil
            }
    }
}
