import Foundation
import Observation

extension AcornStore {
    public func setComputerCapabilities(_ caps: ComputerCapabilities) {
        guard caps != computerCapabilities else { return }
        computerCapabilities = caps
        stream?.send(.computerStatus(caps))
    }

    func handleComputerRequest(_ req: ComputerRequest) {
        guard let executor = computerExecutor, computerCapabilities?.enabled == true else {
            stream?.send(.computerResponse(ComputerResponse(requestId: req.requestId, ok: false, result: nil,
                                                            error: "This device does not allow bots to use it. Turn on \"Let bots use this Mac\" in Acorn settings.")))
            return
        }
        activeComputerRequests.append(ActiveComputerRequest(request: req, startedAt: Date()))
        noteComputerUse(req)
        computerTasks[req.requestId] = Task { [weak self] in
            let response: ComputerResponse
            do {
                let result = try await executor.perform(req)
                try Task.checkCancellation()
                response = ComputerResponse(requestId: req.requestId, ok: true, result: result, error: nil)
            } catch is CancellationError {
                response = ComputerResponse(requestId: req.requestId, ok: false, result: nil, error: "Canceled.")
            } catch {
                let message = (error as? LocalizedError)?.errorDescription ?? error.localizedDescription
                response = ComputerResponse(requestId: req.requestId, ok: false, result: nil, error: message)
            }
            guard let self else { return }
            self.stream?.send(.computerResponse(response))
            self.noteComputerUse(req)
            self.activeComputerRequests.removeAll { $0.id == req.requestId }
            self.computerTasks[req.requestId] = nil
        }
    }

    public func stopAllComputerActions() {
        for t in computerTasks.values { t.cancel() }
    }

    private func noteComputerUse(_ req: ComputerRequest) {
        guard let thread = req.threadId ?? bot(req.botId)?.threadId else { return }
        computerThreads[thread] = (req.botId, Date())
    }

    public func stopComputerUse(by botIds: Set<String>, now: Date = Date()) async {
        stopAllComputerActions()
        let threads = computerThreads.filter { thread, use in
            guard botIds.contains(use.bot) else { return false }
            return now.timeIntervalSince(use.at) < 600
                || activeComputerRequests.contains { ($0.request.threadId ?? bot($0.request.botId)?.threadId) == thread }
        }.keys
        computerThreads = [:]
        for thread in threads {
            do { try await api.cancelTurn(thread: thread) } catch { report(error) }
        }
    }

    func connectAppleHost() {
        appleHost?.onChange = { [weak self] in self?.sendAppleReport() }
        sendAppleReport()
    }

    func sendAppleReport() {
        guard let appleHost else { return }
        stream?.send(.appleStatus(appleHost.report))
    }

    func handleAppleRequest(_ req: ComputerRequest) {
        guard let appleHost else {
            stream?.send(.computerResponse(ComputerResponse(requestId: req.requestId, ok: false, result: nil, error: "This app does not offer Apple data.", code: "unknown_action")))
            return
        }
        appleTasks[req.requestId] = Task { [weak self] in
            let response: ComputerResponse
            do {
                response = ComputerResponse(requestId: req.requestId, ok: true, result: try await appleHost.perform(req), error: nil)
            } catch is CancellationError {
                response = ComputerResponse(requestId: req.requestId, ok: false, result: nil, error: "Canceled.")
            } catch {
                let e = AcornError.from(error)
                response = ComputerResponse(requestId: req.requestId, ok: false, result: nil, error: e.message, code: e.code)
            }
            self?.stream?.send(.computerResponse(response))
            self?.appleTasks[req.requestId] = nil
        }
    }

    public func refreshApple() async { await refresh({ try await self.api.apple() }) { self.apple = $0 } }

    public func setAppleKinds(_ kinds: Set<AppleKind>, bot botId: String) async throws {
        let before = apple
        let list = AppleKind.allCases.filter(kinds.contains).map(\.rawValue)
        apple?.bots[botId] = list
        do { apple = try await api.setAppleKinds(bot: botId, list) } catch {
            apple = before
            throw error
        }
    }
}
