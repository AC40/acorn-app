#if os(macOS)
import Darwin
import Foundation

/// Runs a program in its own process group with a timeout and capped output.
/// Cancelling the calling task, or the timeout, kills the whole group (the shell and
/// everything it started): SIGTERM first, SIGKILL two seconds later. What a command
/// leaves running after its own end (`server &`) lives on, as in a terminal.
enum ProcessRunner {
    enum End: Sendable { case byItself, timedOut, cancelled }

    struct Output: Sendable {
        var data = Data()
        var truncated = false
    }

    struct Result: Sendable {
        var exitCode: Int32
        var end: End
        var stdout: Output
        var stderr: Output
    }

    static func run(executable: String, arguments: [String], stdin: Data = Data(),
                    workingDirectory: String, environment: [String: String] = ProcessInfo.processInfo.environment,
                    timeout: TimeInterval, outputLimit: Int) async throws -> Result {
        let (input, output, errors) = try pipes()

        var actions: posix_spawn_file_actions_t?
        posix_spawn_file_actions_init(&actions)
        defer { posix_spawn_file_actions_destroy(&actions) }
        posix_spawn_file_actions_adddup2(&actions, input.read, 0)
        posix_spawn_file_actions_adddup2(&actions, output.write, 1)
        posix_spawn_file_actions_adddup2(&actions, errors.write, 2)
        posix_spawn_file_actions_addchdir(&actions, workingDirectory)

        // Every other descriptor of the app stays closed in the program.
        var attributes: posix_spawnattr_t?
        posix_spawnattr_init(&attributes)
        defer { posix_spawnattr_destroy(&attributes) }
        posix_spawnattr_setflags(&attributes, Int16(POSIX_SPAWN_SETPGROUP | POSIX_SPAWN_CLOEXEC_DEFAULT))
        posix_spawnattr_setpgroup(&attributes, 0)

        var pid: pid_t = 0
        let status = withCStrings([executable] + arguments) { cArgs in
            withCStrings(environment.map { "\($0.key)=\($0.value)" }) { cEnv in
                posix_spawn(&pid, executable, &actions, &attributes, cArgs, cEnv)
            }
        }
        close(input.read); close(output.write); close(errors.write)
        guard status == 0 else {
            close(input.write); close(output.read); close(errors.read)
            throw ComputerError(.failed, "Could not start \(executable) (\(String(cString: strerror(status)))).")
        }

        send(stdin, to: input.write)
        let stdout = PipeReader(output.read, limit: outputLimit), stderr = PipeReader(errors.read, limit: outputLimit)
        let group = ProcessGroup(pid)
        let timer = Task {
            try await Task.sleep(for: .seconds(timeout))
            group.kill(.timedOut)
        }
        defer { timer.cancel() }
        let exitCode = await withTaskCancellationHandler { await group.wait() } onCancel: { group.kill(.cancelled) }
        async let out = stdout.output(), err = stderr.output()
        return await Result(exitCode: exitCode, end: group.end, stdout: out, stderr: err)
    }

    private typealias Pipe = (read: Int32, write: Int32)

    private static func pipes() throws -> (Pipe, Pipe, Pipe) {
        var made: [Int32] = []
        for _ in 0..<3 {
            var ends: [Int32] = [0, 0]
            guard pipe(&ends) == 0 else {
                let reason = String(cString: strerror(errno))
                made.forEach { close($0) }
                throw ComputerError(.failed, "Could not create pipes (\(reason)).")
            }
            made += ends
        }
        return ((made[0], made[1]), (made[2], made[3]), (made[4], made[5]))
    }

    private static func send(_ data: Data, to fd: Int32) {
        // A program that ended without reading is an error of the write here, not a signal that ends the app.
        _ = fcntl(fd, F_SETNOSIGPIPE, 1)
        guard !data.isEmpty else { close(fd); return }
        DispatchQueue.global().async {
            data.withUnsafeBytes { raw in
                var offset = 0
                while offset < raw.count {
                    let n = write(fd, raw.baseAddress! + offset, raw.count - offset)
                    if n < 0, errno == EINTR { continue }
                    if n <= 0 { break }
                    offset += n
                }
            }
            close(fd)
        }
    }

    private static func withCStrings<R>(_ strings: [String], _ body: ([UnsafeMutablePointer<CChar>?]) -> R) -> R {
        var ptrs: [UnsafeMutablePointer<CChar>?] = strings.map { strdup($0) }
        ptrs.append(nil)
        defer { ptrs.forEach { free($0) } }
        return body(ptrs)
    }
}

/// The program and everything it started.
private final class ProcessGroup: @unchecked Sendable {
    private let lock = NSLock()
    private let pid: pid_t
    private var reaped = false
    private var why = ProcessRunner.End.byItself
    var end: ProcessRunner.End { lock.withLock { why } }

    init(_ pid: pid_t) { self.pid = pid }

    func kill(_ reason: ProcessRunner.End) {
        lock.withLock {
            guard !reaped, why == .byItself else { return }
            why = reason
            Darwin.kill(-pid, SIGTERM)
        }
        DispatchQueue.global().asyncAfter(deadline: .now() + 2) { [self] in
            // Once the program is gone its number can belong to another one.
            lock.withLock { if !reaped { Darwin.kill(-pid, SIGKILL) } }
        }
    }

    /// Waits for the program; the exit status, or 128 + signal as in a shell.
    func wait() async -> Int32 {
        await withCheckedContinuation { c in
            DispatchQueue.global().async { [self] in
                var status: Int32 = 0
                while waitpid(pid, &status, 0) == -1 && errno == EINTR {}
                lock.withLock {
                    // It was stopped, and what it started ignored that.
                    if why != .byItself { Darwin.kill(-pid, SIGKILL) }
                    reaped = true
                }
                c.resume(returning: (status & 0x7F) == 0 ? (status >> 8) & 0xFF : 128 + (status & 0x7F))
            }
        }
    }
}

/// Reads a pipe to its end and keeps at most `limit` bytes. All state is on the queue.
private final class PipeReader: @unchecked Sendable {
    private let queue = DispatchQueue(label: "app.acorn.computer.pipe")
    private let source: any DispatchSourceRead
    private var result = ProcessRunner.Output()
    private var isOver = false
    private var waiting: CheckedContinuation<ProcessRunner.Output, Never>?

    init(_ fd: Int32, limit: Int) {
        source = DispatchSource.makeReadSource(fileDescriptor: fd, queue: queue)
        // The source holds the reader until the pipe is closed, so that a background
        // child can write on after the answer went out.
        source.setEventHandler { [self] in
            var buffer = [UInt8](repeating: 0, count: 65_536)
            let n = read(fd, &buffer, buffer.count)
            if n > 0 {
                let room = limit - result.data.count
                result.data.append(contentsOf: buffer[0..<max(0, min(n, room))])
                if n > room { result.truncated = true }
            } else if n == 0 || errno != EINTR {
                source.cancel()
                isOver = true
                answer()
            }
        }
        source.setCancelHandler { close(fd) }
        source.resume()
    }

    private func answer() {
        waiting?.resume(returning: result)
        waiting = nil
    }

    /// What was written until the pipe closed. A background child may hold it open:
    /// then what came within a second.
    func output() async -> ProcessRunner.Output {
        await withCheckedContinuation { c in
            queue.async { [self] in
                waiting = c
                if isOver { return answer() }
                queue.asyncAfter(deadline: .now() + 1) { [self] in answer() }
            }
        }
    }
}
#endif
