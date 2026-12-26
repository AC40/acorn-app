import SwiftUI

/// How a trigger that looks at something by itself is doing: the facts, why
/// it paused or what failed, Resume and Check Now.
struct TriggerStatus<Rows: View, Actions: View>: View {
    var routine: Routine
    var trigger: RoutineTrigger
    /// "Every 10 minutes", "checked an hour ago".
    var facts: [String]
    var canCheck = true
    /// Under the facts.
    @ViewBuilder var rows: Rows
    /// After Resume. The view shows the error of what they run.
    @ViewBuilder var actions: (_ run: @escaping (@escaping () async throws -> Void) -> Void) -> Actions
    @Environment(AcornStore.self) private var store
    @State private var asked: CheckAsk?
    @State private var error: AcornError?

    /// A trigger that paused meanwhile is not checked.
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
                    // The server looks at the events of a routine only while it is on.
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

    /// The server answers at once and checks then; what it finds comes with `routine.updated`.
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

/// A check the user asked for. It is open until the trigger has a newer one
/// than the one before it.
struct CheckAsk {
    var after: Date?
    func isOpen(_ state: TriggerState?) -> Bool { state?.lastCheckAt == after }
}
