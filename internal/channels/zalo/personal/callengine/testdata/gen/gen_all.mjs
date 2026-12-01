// Regenerates every golden file. See README.md.
await import("./gen_codec.mjs");
await import("./gen_srtp.mjs");
await import("./gen_transport.mjs");
await import("./gen_call_event.mjs");
await import("./gen_controller.mjs");
