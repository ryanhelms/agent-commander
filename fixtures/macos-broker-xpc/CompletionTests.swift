import Foundation

@main enum CompletionTests {
    static func main() {
        // Error/invalidation before a later valid reply must remain failed.
        for first in [Outcome.unavailable, .accepted] {
            let completion = Completion()
            completion.finish(first)
            completion.finish(first == .accepted ? .unavailable : .accepted)
            precondition(completion.wait() == first)
        }

        // A callback after a timeout must not turn that timeout into success.
        let timedOut = Completion(deadline: .now())
        precondition(timedOut.wait() == .timedOut)
        timedOut.finish(.accepted)
        precondition(timedOut.snapshot() == .timedOut)

        // Force both callback orderings through different queues.
        for first in [Outcome.unavailable, .accepted] {
            let completion = Completion()
            let firstFinished = DispatchSemaphore(value: 0)
            let group = DispatchGroup()
            group.enter()
            DispatchQueue.global().async {
                completion.finish(first)
                firstFinished.signal()
                group.leave()
            }
            group.enter()
            DispatchQueue.global().async {
                firstFinished.wait()
                completion.finish(first == .accepted ? .unavailable : .accepted)
                group.leave()
            }
            group.wait()
            precondition(completion.wait() == first)
        }

        // Concurrent completions cannot be changed after one wins.
        for _ in 0..<1000 {
            let completion = Completion()
            let group = DispatchGroup()
            for value in [Outcome.unavailable, .accepted] {
                group.enter()
                DispatchQueue.global().async {
                    completion.finish(value)
                    group.leave()
                }
            }
            group.wait()
            let result = completion.wait()
            completion.finish(result == .accepted ? .unavailable : .accepted)
            precondition(completion.snapshot() == result)
        }

        // Reproduce the gap: the waiter has observed its expired deadline but
        // has not acquired the lock while a late accepted callback owns it.
        let deadline = DispatchTime(uptimeNanoseconds: DispatchTime.now().uptimeNanoseconds - 1)
        let callbackInClock = DispatchSemaphore(value: 0)
        let releaseClock = DispatchSemaphore(value: 0)
        let timeoutObserved = DispatchSemaphore(value: 0)
        let callbackDone = DispatchSemaphore(value: 0)
        let waitDone = DispatchSemaphore(value: 0)
        let raced = Completion(deadline: deadline, now: {
            callbackInClock.signal()
            releaseClock.wait()
            return deadline.uptimeNanoseconds + 1
        })
        DispatchQueue.global().async {
            raced.finish(.accepted)
            callbackDone.signal()
        }
        callbackInClock.wait()
        DispatchQueue.global().async {
            precondition(raced.wait(onTimeout: { timeoutObserved.signal() }) == .timedOut)
            waitDone.signal()
        }
        timeoutObserved.wait()
        releaseClock.signal()
        callbackDone.wait()
        waitDone.wait()
        precondition(raced.snapshot() == .timedOut)
        print("completion ordering checks passed")
    }
}
