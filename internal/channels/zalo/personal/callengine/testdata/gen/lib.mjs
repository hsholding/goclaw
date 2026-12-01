// Shared helpers for the golden-vector generators.
import { Buffer } from "node:buffer";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

export const dist =
    process.env.ZCA_JS_DIST || "/Users/phamchithanh/Tool/node_modules/@softtynet/zca-js/dist";

export async function load(rel) {
    return import(pathToFileURL(path.join(dist, rel)).href);
}

// enc converts a JS value to plain JSON: Buffers become {"$hex": "..."},
// undefined properties are dropped, non-finite numbers become {"$num": "NaN"}.
export function enc(v) {
    if (v === undefined) return undefined;
    if (v === null) return null;
    if (Buffer.isBuffer(v) || v instanceof Uint8Array) return { $hex: Buffer.from(v).toString("hex") };
    if (typeof v === "number" && !Number.isFinite(v)) return { $num: String(v) };
    if (Array.isArray(v)) return v.map((x) => (x === undefined ? null : enc(x)));
    if (typeof v === "object") {
        const out = {};
        for (const [k, val] of Object.entries(v)) {
            const e = enc(val);
            if (e !== undefined) out[k] = e;
        }
        return out;
    }
    return v;
}

export function hex(s) {
    return Buffer.from(s.replace(/\s+/g, ""), "hex");
}

export function write(name, data) {
    const here = path.dirname(fileURLToPath(import.meta.url));
    const file = path.join(here, "..", name);
    fs.writeFileSync(file, JSON.stringify(data, null, 1) + "\n");
    console.log("wrote", file);
}

// Deterministic PRNG (mulberry32) so the vectors are reproducible.
export function prng(seed) {
    let a = seed >>> 0;
    return function next() {
        a = (a + 0x6d2b79f5) >>> 0;
        let t = a;
        t = Math.imul(t ^ (t >>> 15), t | 1);
        t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
        return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
    };
}
