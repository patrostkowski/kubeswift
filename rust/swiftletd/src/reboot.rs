//! rebootPolicy: Terminate. Cloud Hypervisor resets a rebooting guest in place,
//! so a one-shot setting such as boot.device: Network would apply again. With
//! exitOnReboot set, the launcher ends on the guest's reboot instead and the
//! controller starts a new one from the current spec.
//!
//! The reboot is seen through Cloud Hypervisor's `rebooting` event. Events can
//! be lost (see swift_ch_client::events); a lost one leaves that reboot an
//! in-place reset, as without the policy.

use std::sync::atomic::{AtomicBool, Ordering};
use std::time::Duration;

use swift_ch_client::events::EVENT_REBOOTING;
use swift_ch_client::EventStream;

/// The launcher container's termination message after a guest reboot. The
/// controller matches it (LauncherRebootedMessage in internal/controller/swiftguest).
pub const TERMINATION_MESSAGE: &str = "guest-rebooted";
const TERMINATION_LOG: &str = "/dev/termination-log";
const EVENT_SOURCE_VM: &str = "vm";
const WAIT_STEP: Duration = Duration::from_secs(60);

static REBOOTED: AtomicBool = AtomicBool::new(false);

/// Whether the hypervisor was stopped because the guest rebooted.
pub fn rebooted() -> bool {
    REBOOTED.load(Ordering::SeqCst)
}

/// Watches the event stream and stops the hypervisor at the guest's first
/// reboot. Ends with the stream.
pub fn spawn_watch(stream: &'static EventStream) {
    let cursor = stream.cursor();
    let spawned = std::thread::Builder::new()
        .name("reboot-watch".to_string())
        .spawn(move || watch(stream, cursor));
    if let Err(e) = spawned {
        log::warn!(
            "reboot_watch_unavailable err={} (a reboot resets in place)",
            e
        );
    }
}

fn watch(stream: &EventStream, mut cursor: u64) {
    loop {
        let batch = stream.wait_since(cursor, WAIT_STEP);
        cursor = batch.cursor;
        if batch.events.iter().any(is_reboot) {
            REBOOTED.store(true, Ordering::SeqCst);
            log::info!("guest_rebooting; stopping the hypervisor (rebootPolicy=Terminate)");
            if let Err(e) = crate::shutdown::kill_hypervisor() {
                log::error!("reboot_stop_failed: {}", e);
            }
            return;
        }
        if batch.closed {
            return;
        }
    }
}

fn is_reboot(e: &swift_ch_client::events::Event) -> bool {
    e.source == EVENT_SOURCE_VM && e.event == EVENT_REBOOTING
}

/// Tells the controller, through the container's termination message, that the
/// launcher ended on a reboot.
pub fn write_termination_message() {
    if let Err(e) = std::fs::write(TERMINATION_LOG, TERMINATION_MESSAGE) {
        log::warn!("termination_message_write_failed: {}", e);
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::collections::BTreeMap;

    fn ev(source: &str, event: &str) -> swift_ch_client::events::Event {
        swift_ch_client::events::Event {
            since_start: Duration::ZERO,
            source: source.to_string(),
            event: event.to_string(),
            properties: BTreeMap::new(),
        }
    }

    #[test]
    fn only_the_vm_rebooting_event_is_a_reboot() {
        assert!(is_reboot(&ev("vm", "rebooting")));
        assert!(!is_reboot(&ev("vm", "rebooted")));
        assert!(!is_reboot(&ev("vm", "shutdown")));
        assert!(!is_reboot(&ev("virtio-device", "rebooting")));
    }

    #[test]
    fn watch_ends_when_the_stream_closes_without_a_reboot() {
        let stream = EventStream::detached();
        stream.record([ev("vm", "paused")], 0);
        stream.close();
        watch(&stream, 0);
        assert!(!rebooted());
    }
}
