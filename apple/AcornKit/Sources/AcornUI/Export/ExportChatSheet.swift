import SwiftUI

/// A chat as a file: Markdown or PDF, all of it or some days, with its
/// attachments if wanted.
struct ExportChatSheet: View {
    enum Format: String, CaseIterable { case markdown = "Markdown", pdf = "PDF" }
    enum Range: Hashable, CaseIterable {
        case all, week, month, days
        var title: LocalizedStringKey {
            switch self {
            case .all: "Everything"
            case .week: "Last 7 days"
            case .month: "Last 30 days"
            case .days: "Choose days"
            }
        }
    }

    var chat: ChatEntry
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @State private var format = Format.markdown
    @State private var range = Range.all
    @State private var first = Calendar.current.date(byAdding: .day, value: -7, to: Date()) ?? Date()
    @State private var last = Date()
    @State private var thinking = false
    @State private var files = false
    @State private var work: Task<Void, Never>?
    /// How far the PDF is; nil while the server works.
    @State private var progress: Double?
    @State private var error: AcornError?
    @State private var isDone = false

    /// The bar of a phone has no room for more than the name between "Cancel"
    /// and "Export".
    private static func title(_ name: String) -> String {
        #if os(iOS)
        name
        #else
        String(localized: "Export \(name)")
        #endif
    }

    var body: some View {
        SheetScaffold(Self.title(chat.name), size: CGSize(width: 460, height: 440), cancelTitle: isDone ? String(localized: "Done") : String(localized: "Cancel"),
                      onCancel: { work?.cancel(); dismiss() }, confirm: SheetConfirm(work == nil ? String(localized: "Export") : String(localized: "Exporting…"), disabled: work != nil, action: export)) {
            Form {
                Section {
                    SegmentedChoice(String(localized: "Format"), selection: $format, options: Format.allCases, showsTitle: true) { $0.rawValue }
                    Picker("Time", selection: $range) { ForEach(Range.allCases, id: \.self) { Text($0.title).tag($0) } }
                    if range == .days {
                        DatePicker("From", selection: $first, in: ...last, displayedComponents: .date)
                        DatePicker("To", selection: $last, in: first..., displayedComponents: .date)
                    }
                }
                Section {
                    Toggle("With attachments, as a zip", isOn: $files).tint(AcornColor.moss)
                    Toggle("With what bots were thinking", isOn: $thinking).tint(AcornColor.moss)
                } footer: {
                    Text("The file says who wrote what and when. Each step of a bot is one line. The values of your secrets are left out.")
                        .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                }
                if work != nil {
                    Section {
                        HStack(spacing: 10) {
                            ProgressView().controlSize(.small)
                            Text(progress.map { String(localized: "Drawing the PDF, \(Int($0 * 100))%") } ?? String(localized: "Reading the chat…"))
                                .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).monospacedDigit()
                        }
                        .accessibilityElement(children: .combine)
                    }
                }
                if let error { Section { ErrorMessageView(error) } }
            }
            .formStyle(.grouped)
            .disabled(work != nil)
        }
        .onDisappear { work?.cancel() }
        #if os(iOS)
        .acornPartSheet()
        #endif
    }

    private var thread: String {
        switch chat {
        case .bot(let b): b.threadId
        case .group(let g): g.threadId
        }
    }

    static func options(_ range: Range, first: Date, last: Date, thinking: Bool, now: Date = Date(), calendar: Calendar = .current) -> ChatExportOptions {
        let today = calendar.startOfDay(for: now)
        func day(_ n: Int, from d: Date) -> Date? { calendar.date(byAdding: .day, value: n, to: calendar.startOfDay(for: d)) }
        return switch range {
        case .all: .init(thinking: thinking)
        case .week: .init(from: day(-6, from: today), thinking: thinking)
        case .month: .init(from: day(-29, from: today), thinking: thinking)
        case .days: .init(from: calendar.startOfDay(for: first), to: day(1, from: last), thinking: thinking)
        }
    }

    private func export() {
        error = nil
        progress = nil
        let options = Self.options(range, first: first, last: last, thinking: thinking)
        let name = String(localized: "Chat with \(chat.name) \(Date().formatted(.iso8601.year().month().day()))").replacingOccurrences(of: "/", with: "-")
        work = Task {
            defer { work = nil }
            do {
                let api = store.api
                var file = FilePreviewLoader.tempURL(name: name + (format == .pdf ? ".pdf" : ".md"))
                if format == .pdf || !files {
                    let text = try await api.exportChat(thread: thread, options)
                    if format == .pdf {
                        progress = 0
                        try await ChatPDF.write(String(decoding: text, as: UTF8.self), to: file) { progress = $0 }
                        progress = nil
                    } else { try text.write(to: file) }
                }
                if files {
                    let zip = FilePreviewLoader.tempURL(name: name + ".zip")
                    try await api.exportChatZip(thread: thread, options, pdf: format == .pdf ? file : nil, to: zip)
                    file = zip
                }
                try Task.checkCancellation()
                Haptics.success()
                #if os(macOS)
                dismiss() // the panel is a window of its own
                #else
                isDone = true
                #endif
                // The sheet may be gone by then, so the chat's window says what went wrong.
                do { try await FileExport.saveOrShare(file) } catch { store.report(error) }
            } catch {
                if !Task.isCancelled { self.error = AcornError.from(error) }
            }
        }
    }
}
