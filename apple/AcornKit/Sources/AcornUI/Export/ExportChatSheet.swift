import SwiftUI

/// A chat as a file: Markdown or PDF, all of it or some days, with its
/// attachments if wanted.
struct ExportChatSheet: View {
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
    @State private var format = ChatExport.Format.markdown
    @State private var range = Range.all
    @State private var first = Calendar.current.date(byAdding: .day, value: -7, to: Date()) ?? Date()
    @State private var last = Date()
    @State private var thinking = false
    @State private var files = false
    @State private var export = ChatExport()
    @State private var work: Task<Void, Never>?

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
        SheetScaffold(Self.title(chat.name), size: CGSize(width: 460, height: 440), cancelTitle: export.state == .done ? String(localized: "Done") : String(localized: "Cancel"),
                      onCancel: { work?.cancel(); dismiss() }, confirm: SheetConfirm(export.isRunning ? String(localized: "Exporting…") : String(localized: "Export"), disabled: export.isRunning, action: start)) {
            Form {
                Section {
                    SegmentedChoice(String(localized: "Format"), selection: $format, options: ChatExport.Format.allCases, showsTitle: true) { $0.rawValue }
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
                switch export.state {
                case .idle, .done: EmptyView()
                case .reading, .drawing:
                    Section {
                        HStack(spacing: 10) {
                            ProgressView().controlSize(.small)
                            Text(doing)
                                .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).monospacedDigit()
                        }
                        .accessibilityElement(children: .combine)
                    }
                case .failed(let error): Section { ErrorMessageView(error) }
                }
            }
            .formStyle(.grouped)
            .disabled(export.isRunning)
        }
        .onDisappear { work?.cancel() }
        #if os(iOS)
        .acornPartSheet()
        #endif
    }

    private var doing: String {
        if case .drawing(let part) = export.state { return String(localized: "Drawing the PDF, \(Int(part * 100))%") }
        return String(localized: "Reading the chat…")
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

    private func start() {
        let options = Self.options(range, first: first, last: last, thinking: thinking)
        let name = String(localized: "Chat with \(chat.name) \(Date().formatted(.iso8601.year().month().day()))").replacingOccurrences(of: "/", with: "-")
        work = Task {
            guard let file = await export.file(of: chat.threadId, named: name, as: format, options, withFiles: files, api: store.api) else { return }
            Haptics.success()
            #if os(macOS)
            dismiss() // the panel is a window of its own
            #endif
            // The sheet may be gone by then, so the chat's window says what went wrong.
            do { try await FileExport.saveOrShare(file) } catch { store.report(error) }
        }
    }
}
