#if os(macOS)
import AppKit
import SwiftUI

/// Menu bar: what waits for you, what runs, and the way to a quick message.
public struct MenuBarContent: View {
    @Environment(AppModel.self) private var app
    @Environment(\.openWindow) private var openWindow

    public init() {}

    public var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack(spacing: 8) {
                AcornMark().frame(width: 22, height: 22)
                Text("Acorn").font(.acornHeadline)
                Spacer()
                if let store = app.store { ServerStatusBadge().environment(store) }
            }
            if let lock = app.system?.lock, lock.isLocked {
                AppLockScreen(lock: lock, isSmall: true).frame(height: 180)
            } else if let store = app.store {
                content(store).environment(store)
            } else {
                Text("Not connected to a server.").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
            }
            Divider()
            HStack {
                Button("Open Acorn") {
                    NSApp.activate()
                    openWindow(id: "main")
                }
                Spacer()
                Button("Quit") { NSApp.terminate(nil) }
            }
            .buttonStyle(.acornLink(.acornCallout, tint: AcornColor.inkSecondary))
        }
        .padding(14)
        .frame(width: 360)
        .background(AcornColor.canvas)
        .acornThemed()
    }

    @ViewBuilder
    func content(_ store: AcornStore) -> some View {
        let approvals = store.pendingApprovals
        if !approvals.isEmpty {
            Text("Needs you").acornSectionLabel()
            ScrollView {
                VStack(spacing: 8) {
                    ApprovalList(approvals: approvals, showsBot: true)
                }
            }
            .frame(maxHeight: 360)
            .approvalKeys(for: approvals)
        }
        let tasks = store.openTasks
        if !tasks.isEmpty {
            Text("Running").acornSectionLabel()
            VStack(spacing: 0) {
                ForEach(Array(tasks.prefix(4).enumerated()), id: \.element.id) { i, task in
                    if i > 0 { RowDivider(inset: 54) }
                    TaskRow(task: task, showsBot: true)
                        .simultaneousGesture(TapGesture().onEnded {
                            NSApp.activate()
                            openWindow(id: "main")
                        })
                }
            }
            .acornSurface()
            if tasks.count > 4 { Text("and \(tasks.count - 4) more").font(.acornCaption).foregroundStyle(AcornColor.inkTertiary) }
        }
        MeetingMenuBarRows {
            NSApp.activate()
            openWindow(id: "main")
        }
        // No field here: the panel it opens shows the answer too.
        Button { QuickMessageCenter.shared.open(app) } label: {
            HStack(spacing: 8) {
                Image(systemName: AppAction.quickMessage.symbol).font(.system(size: 11, weight: .semibold)).foregroundStyle(AcornColor.accent)
                Text(AppAction.quickMessage.title).foregroundStyle(AcornColor.ink)
                Spacer(minLength: 8)
                if quickKey.setting.isOn { KeyCap(quickKey.setting.combo.display) }
            }
            .font(.acornCallout)
            .padding(.horizontal, 10).padding(.vertical, 8)
            .acornSurface(radius: Radius.m)
            .contentShape(Rectangle())
        }
        .buttonStyle(.acornTile(Radius.m))
        .disabled(store.bots.isEmpty)
        .accessibilityIdentifier("menubar.quick")
    }

    private var quickKey: QuickKey { QuickMessageCenter.shared.key }
}

/// The menu bar icon: the acorn, with a dot when something needs you.
public struct MenuBarLabel: View {
    @Environment(AppModel.self) private var app
    public init() {}
    public var body: some View {
        let hides = app.isLocked && app.system?.lock.hidesOutside == true
        let count = hides ? 0 : app.store?.pendingApprovals.count ?? 0
        Image(nsImage: count > 0 ? AcornGlyph.waiting : AcornGlyph.plain)
            .accessibilityLabel(count > 0 ? "Acorn, \(count) approvals" : "Acorn")
    }
}
#endif
