import AcornKit
import SwiftUI

extension EnvironmentValues {
    @Entry var onPaper = false
}

struct DataViewState: Equatable {
    var search = ""
    var filters: [DataFilter] = []
    var sort: DataSort?
    var isPlain: Bool { search.isEmpty && filters.isEmpty && sort == nil }
}

struct DataViewRef: Hashable, Identifiable {
    var spec: DataViewSpec
    var tableId: String
    var id: Self { self }
}

enum DataSheet: Identifiable {
    case row(PageTableStore, String)
    case add(PageTableStore, PageCells)
    case history(PageTableStore)

    var id: String {
        switch self {
        case .row(let t, let r): "row-\(t.id)-\(r)"
        case .add(let t, _): "add-\(t.id)"
        case .history(let t): "history-\(t.id)"
        }
    }
}

@Observable
final class PageDataContext {
    let data: PageDataStore
    let readOnly: Bool
    var sheet: DataSheet?
    var expanded: DataViewRef?
    var asking: PageAction?
    private(set) var pressing: Set<String> = []
    private var states: [DataViewRef: DataViewState]
    @ObservationIgnored private var answer: ((Bool) -> Void)?
    @ObservationIgnored weak var undoManager: UndoManager?
    @ObservationIgnored private let undoTarget = NSObject()
    @ObservationIgnored let bridge = PageBridgeHost()

    private static var remembered: [String: [DataViewRef: DataViewState]] = [:]

    init(pageId: String, store: AcornStore, readOnly: Bool = false) {
        data = PageDataStore(pageId: pageId, store: store)
        self.readOnly = readOnly
        states = Self.remembered[pageId] ?? [:]
        data.onOwnChange = { [weak self] table, change in self?.offerUndo(table, change.id) }
        data.onTableChange = { [weak self] table in self?.bridge.changed(table.info.name) }
        bridge.session = PageBridgeSession(data: data) { [weak self] action in await self?.agree(action) ?? false }
    }

    isolated deinit { undoManager?.removeAllActions(withTarget: undoTarget) }

    subscript(ref: DataViewRef) -> DataViewState {
        get { states[ref] ?? DataViewState() }
        set {
            states[ref] = newValue.isPlain ? nil : newValue
            Self.remembered[data.pageId] = states
        }
    }

    private func offerUndo(_ table: PageTableStore, _ changeId: String) {
        onUndo { $0.takeBack(table, Task { changeId }) }
        undoManager?.setActionName(String(localized: "Change of “\(table.info.title)”"))
    }

    private func onUndo(_ act: @escaping @MainActor (PageDataContext) -> Void) {
        undoManager?.registerUndo(withTarget: undoTarget) { [weak self] _ in
            MainActor.assumeIsolated { if let self { act(self) } }
        }
    }

    private func takeBack(_ table: PageTableStore, _ change: Task<String?, Never>) {
        let undone = Task { () -> String? in
            guard let id = await change.value else { return nil }
            do { return try await table.undo(id).change?.id } catch {
                data.notice = PageDataNotice(.failed, AcornError.from(error).message)
                return nil
            }
        }
        onUndo { $0.takeBack(table, undone) }
    }

    func press(_ action: PageAction) {
        guard !readOnly, !pressing.contains(action.key) else { return }
        Task {
            if !action.confirmed { guard await agree(action) else { return } }
            pressing.insert(action.key)
            defer { pressing.remove(action.key) }
            do {
                try await data.press(action, confirm: !action.confirmed)
                Haptics.tap()
            } catch {
                data.notice = PageDataNotice(.failed, AcornError.from(error).message)
                await data.refresh()
            }
        }
    }

    private func agree(_ action: PageAction) async -> Bool {
        guard asking == nil else { return false }
        return await withCheckedContinuation { c in
            answer = { c.resume(returning: $0) }
            asking = action
        }
    }

    func reply(_ yes: Bool) {
        let a = answer
        answer = nil
        asking = nil
        a?(yes)
    }

    func loadAll() async {
        for t in data.liveTables { await t.load() }
    }

    func exportTable(_ name: String?) -> PageExport.Table? {
        data.table(name).flatMap { $0.info.deleted || !$0.isLoaded ? nil : ($0.info, $0.rows) }
    }

    func open(_ table: PageTableStore) {
        expanded = DataViewRef(spec: DataViewSpec(kind: .table, data: table.info.name), tableId: table.id)
    }

    func saveCSV(_ table: PageTableStore, _ rows: [PageDataRow]? = nil) {
        Task {
            do {
                let text = "\u{FEFF}" + PageExport.csv(table.info, rows ?? table.rows)
                try await FileExport.saveOrShare(FileExport.temporaryFile(Data(text.utf8), name: table.info.name + ".csv"))
            } catch { data.notice = PageDataNotice(.failed, AcornError.from(error).message) }
        }
    }
}

struct PageDataHost: ViewModifier {
    var context: PageDataContext?
    var pageTitle: String
    @Environment(\.undoManager) private var undoManager
    @Environment(AcornStore.self) private var store

    func body(content: Content) -> some View {
        ZStack {
            content
                .opacity(context?.expanded == nil ? 1 : 0)
                .allowsHitTesting(context?.expanded == nil)
                .accessibilityHidden(context?.expanded != nil)
                #if os(macOS)
                .disabled(context?.expanded != nil)
                #endif
            if let context, let ref = context.expanded {
                DataFullView(ref: ref, pageTitle: pageTitle)
                    .transition(.opacity)
            }
        }
        .animation(Motion.fade, value: context?.expanded)
        .environment(context)
        .overlay(alignment: .bottom) {
            if let context, let n = context.data.notice {
                DataNoticeBar(notice: n) { if context.data.notice == n { context.data.notice = nil } }
                    .id(n.id)
                    .padding(.horizontal, 16).padding(.bottom, 18)
                    .transition(.riseFromBelow)
            }
        }
        .animation(Motion.standard, value: context?.data.notice)
        .sheet(item: Binding(get: { context?.sheet }, set: { context?.sheet = $0 })) { s in
            Group {
                switch s {
                case .row(let t, let id): DataRowSheet(table: t, rowId: id)
                case .add(let t, let cells): DataRowSheet(table: t, rowId: nil, preset: cells)
                case .history(let t): DataHistorySheet(table: t)
                }
            }
            .environment(context)
            .environment(store)
        }
        .alert(context?.asking.map { "\($0.label)?" } ?? "", isPresented: Binding(get: { context?.asking != nil }, set: { if !$0 { context?.reply(false) } }),
               presenting: context?.asking) { _ in
            Button("Go Ahead") { context?.reply(true) }
            Button("Cancel", role: .cancel) { context?.reply(false) }
        } message: { a in
            Text(a.does + "\n\n" + String(localized: "Acorn asks only the first time."))
        }
        .onChange(of: undoManager, initial: true) { _, m in context?.undoManager = m }
        .onChange(of: context == nil) { context?.undoManager = undoManager }
        .onDisappear { context?.data.stop() }
    }
}

struct DataNoticeBar: View {
    var notice: PageDataNotice
    var close: () -> Void

    var body: some View {
        HStack(spacing: 10) {
            Image(systemName: symbol).foregroundStyle(tint).accessibilityHidden(true)
            Text(notice.text).font(.acornCallout).foregroundStyle(AcornColor.ink).fixedSize(horizontal: false, vertical: true)
            if let title = notice.actionTitle {
                Button(title) { notice.action?(); close() }
                    .buttonStyle(.acornLink(.acornCallout))
            }
            Button(action: close) { Image(systemName: "xmark") }
                .buttonStyle(.acornIcon(size: 22)).accessibilityLabel("Close message")
        }
        .padding(.leading, 14).padding(.trailing, 8).padding(.vertical, 8)
        .acornFloating(radius: Radius.l)
        .frame(maxWidth: 520)
        .accessibilityElement(children: .contain)
        .task {
            Speak.now(notice.text)
            guard notice.kind == .info || notice.kind == .undoable else { return }
            try? await Task.sleep(for: .seconds(7))
            if !Task.isCancelled { close() }
        }
    }

    private var symbol: String {
        switch notice.kind {
        case .info: "info.circle"
        case .undoable: "trash"
        case .conflict: "person.2"
        case .failed: "exclamationmark.triangle"
        }
    }

    private var tint: Color {
        switch notice.kind {
        case .info, .undoable: AcornColor.inkSecondary
        case .conflict: AcornColor.amber
        case .failed: AcornColor.rust
        }
    }
}

struct PageDataMenu: View {
    var context: PageDataContext

    var body: some View {
        if !context.data.tables.isEmpty {
            Section("Data") {
                ForEach(context.data.liveTables) { t in
                    Menu(t.info.title) {
                        Button("Open Table", systemImage: "tablecells") { context.open(t) }
                        Button("Changes…", systemImage: "clock.arrow.circlepath") { context.sheet = .history(t) }
                        Button("Save as CSV", systemImage: "square.and.arrow.down") {
                            Task { await t.load(); context.saveCSV(t) }
                        }
                    }
                }
                ForEach(context.data.tables.filter(\.info.deleted)) { t in
                    Button("Bring Back “\(t.info.title)”", systemImage: "arrow.uturn.backward") { DataDeletedView.restore(t, context) }
                }
            }
        }
    }
}
