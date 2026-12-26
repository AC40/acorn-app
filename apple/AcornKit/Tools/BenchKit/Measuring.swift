import Foundation

/// Pings the main queue from a background thread; the delay until the
/// main thread runs the ping is how long it was busy.
public nonisolated final class Watchdog: @unchecked Sendable {
    private let lock = NSLock()
    private var samples: [Double] = []
    public init() {}
    public func start() {
        Thread.detachNewThread { [self] in
            while true {
                let t0 = DispatchTime.now().uptimeNanoseconds
                let sem = DispatchSemaphore(value: 0)
                DispatchQueue.main.async {
                    let ms = Double(DispatchTime.now().uptimeNanoseconds - t0) / 1e6
                    self.lock.withLock { self.samples.append(ms) }
                    if ms > 50, ProcessInfo.processInfo.environment["BENCH_STALLS"] != nil {
                        print(String(format: "  stall %.0fms at t=%.3fs", ms, Double(t0) / 1e9 - Watchdog.origin))
                    }
                    sem.signal()
                }
                sem.wait()
                usleep(3000)
            }
        }
    }
    public nonisolated(unsafe) static var origin = Double(DispatchTime.now().uptimeNanoseconds) / 1e9
    public func take() -> [Double] { lock.withLock { defer { samples = [] }; return samples } }
}

public nonisolated func cpuSeconds() -> Double {
    var u = rusage()
    getrusage(RUSAGE_SELF, &u)
    return Double(u.ru_utime.tv_sec) + Double(u.ru_utime.tv_usec) / 1e6 + Double(u.ru_stime.tv_sec) + Double(u.ru_stime.tv_usec) / 1e6
}

public nonisolated func footprintMB() -> Double {
    var info = task_vm_info_data_t()
    var count = mach_msg_type_number_t(MemoryLayout<task_vm_info_data_t>.size / MemoryLayout<integer_t>.size)
    let kr = withUnsafeMutablePointer(to: &info) { p in
        p.withMemoryRebound(to: integer_t.self, capacity: Int(count)) { task_info(mach_task_self_, task_flavor_t(TASK_VM_INFO), $0, &count) }
    }
    return kr == KERN_SUCCESS ? Double(info.phys_footprint) / 1_048_576 : -1
}

public func now() -> Double { Double(DispatchTime.now().uptimeNanoseconds) / 1e6 }

public func pct(_ xs: [Double], _ p: Double) -> Double {
    guard !xs.isEmpty else { return 0 }
    let s = xs.sorted()
    return s[min(s.count - 1, Int(Double(s.count - 1) * p))]
}

/// What this thread has computed so far, in milliseconds. Other work on the
/// machine does not count, so two runs can be compared on a busy one.
public nonisolated func threadCPU() -> Double { Double(clock_gettime_nsec_np(CLOCK_THREAD_CPUTIME_ID)) / 1e6 }
