# Storgo product vision

[Português](vision.pt-BR.md) · [Roadmap](../ROADMAP.md)

Storgo aims to turn the devices people already own into a personal cloud.
People choose where their files live and who can access them. Folder sync
makes that control practical in everyday use.

**Current scope.** [v0.4](../ROADMAP.md#v04-completion-checks) stores immutable
objects and copies them between explicitly selected peers on a trusted network.
The [v0.5 pilot](../v0.5.md) lets one destination automatically pull
selected objects. Only the destination can confirm receipt. The folder
experience below is proposed. HTTP and P2P lack authentication and TLS.

## The first question to answer

*I saved a PDF on my laptop while my desktop was off. Can I close the laptop?*

Start with one person, two computers and one folder copied in one direction.
The goal is to install Storgo, pair the devices and choose the folders.
Storgo should retry automatically and show where the current version has
arrived, without asking the person to manage IP addresses or replica counts.

| What the person sees | What it means |
| --- | --- |
| Saved on laptop. Waiting for desktop. | Closing the laptop pauses delivery until both devices can connect again. |
| Received on desktop. Waiting to save in folder. | The desktop has the bytes. A full disk or folder permission can still prevent publication. |
| Version 3 saved in the desktop folder at 14:32. | The laptop can go offline. A new edit starts a new delivery. |
| Both versions kept. Review the conflict. | Someone changed the destination file. Storgo preserved both copies. |

The first prototype leaves destination edits local and does not propagate
deletions. A receipt describes a past event. Keep independent backups for
recovery from deletion, corruption or device loss.

## Where the data lives

1. **Direct.** Start on a trusted local network. The two devices must be
   online together to transfer data. The sender keeps pending work across
   restarts.
2. **Self-hosted.** A third device running the same Storgo service could
   store the file and the instructions needed to deliver it later. Once
   that device confirms durable storage, the laptop can disconnect. The
   desktop still needs to collect the file and confirm the folder update.
3. **Optional managed delivery.** For people without an always-on device,
   explore a paid service that temporarily holds encrypted transfers.
   Require explicit consent, encryption before upload, a key recovery plan
   and clear expiry and deletion rules before a pilot. No provider has
   been selected.

## How to test data sovereignty

- With the internet disconnected, install from a local package, pair devices,
  copy a file and recover a pending transfer without a vendor account or
  subscription. Repeat with a self-hosted node.
- Let the owner choose which devices may write to each folder and revoke
  access. Explain that revocation cannot recall files already delivered.
- Stop Storgo and open delivered files with ordinary applications. Local
  and self-hosted storage must remain usable if a hosted service shuts down.

## How to test simplicity

For each milestone, ask what the person must configure, how they can tell
where a file is and what they can do if delivery stops. In a small pilot,
observe setup, time to first copy, requests for help and whether people can
tell when it is safe to close the laptop. Treat any false confirmation or
lost edit as a reason to stop and fix the workflow.

Ask several people about their last real transfer before expanding scope.
Check how often their devices were online together and whether they needed
a synced folder, a one-time copy or a recoverable backup. Keep individual
requests for media streaming, external sharing and backup as research
questions until repeated observations justify a roadmap change.
