import SwiftUI

struct TriggerStatus<Rows: View, Actions: View>: View {
    var routine: Routine
    var trigger: RoutineTrigger
    var facts: [String]
    var canCheck = true
    @ViewBuilder var rows: Rows
    @ViewBuilder var actions: (_ run: @escaping (@escaping () async throws -> Void) -> Void) -> Actions
    @Environment(AcornStore.self) private var store
    @State private var asked: CheckAsk?
    @State private var error: AcornError?

    private var checking: Bool { canCheck && asked?.isOpen(trigger.state) == true }

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(facts.joined(separator: " · ").capitalizedFirst).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
            rows
            if let reason = trigger.state?.pausedReason {
                Text(reason).font(.acornCaption).foregroundStyle(AcornColor.rust).fixedSize(horizontal: false, vertical: true)
            } else if let e = trigger.state?.lastError {
                Text("Last check failed: \(e)").font(.acornCaption).foregroundStyle(AcornColor.rust).fixedSize(horizontal: false, vertical: true)
            }
            if let error { Text(error.message).font(.acornCaption).foregroundStyle(AcornColor.rust) }
            HStack(spacing: 10) {
                if trigger.paused {
                    Button { run { try await store.resume(routine, trigger: trigger.id) } } label: { Label("Resume", systemImage: "play") }
                        .buttonStyle(.acornSecondary(small: true))
                }
                actions(run)
                if canCheck {
                    Button(action: check) { Label("Check Now", systemImage: "arrow.clockwise") }
                        .buttonStyle(.acornSecondary(small: true))
                        .disabled(trigger.event != nil && !routine.enabled)
                }
                if checking { ProgressView().controlSize(.small).transition(.opacity) }
            }
            .animation(Motion.quick, value: checking)
        }
    }

    private func run(_ work: @escaping () async throws -> Void) {
        Task {
            do { try await work(); error = nil; Haptics.success() } catch { self.error = AcornError.from(error) }
        }
    }

    private func check() {
        asked = CheckAsk(after: trigger.state?.lastCheckAt)
        Task {
            do { try await store.api.checkWatch(routine: routine.id, trigger: trigger.id); error = nil } catch {
                asked = nil
                self.error = AcornError.from(error)
            }
        }
    }
}

extension TriggerStatus where Rows == EmptyView, Actions == EmptyView {
    init(routine: Routine, trigger: RoutineTrigger, facts: [String]) {
        self.init(routine: routine, trigger: trigger, facts: facts, rows: { EmptyView() }, actions: { _ in EmptyView() })
    }
}

struct CheckAsk {
    var after: Date?
    func isOpen(_ state: TriggerState?) -> Bool { state?.lastCheckAt == after }
}
