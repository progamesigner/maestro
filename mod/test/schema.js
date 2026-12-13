// A checker for the subset of JSON Schema 2020-12 that docs/snapshot.schema.json uses. It throws on any other
// keyword, so one it does not know never passes silently. internal/cli/schema_test.go is its Go twin.

const ANNOTATIONS = new Set(["$schema", "$id", "$defs", "title", "description", "$comment"]);
const RULES = new Set(["$ref", "type", "const", "enum", "properties", "required", "additionalProperties", "items",
  "minItems", "maxItems", "minimum", "maximum", "minLength", "pattern", "format", "oneOf"]);
const RFC3339 = /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d+)?(Z|[+-]\d\d:\d\d)$/;

const kind = (v) => (v === null ? "null" : Array.isArray(v) ? "array" : typeof v);

function isType(v, t) {
  switch (t) {
    case "null": case "boolean": case "string": case "array": return kind(v) === t;
    case "object": return kind(v) === "object";
    case "number": return typeof v === "number" && Number.isFinite(v);
    case "integer": return Number.isInteger(v);
  }
  throw new Error(`schema: type ${t} is not supported by this checker`);
}

const same = (a, b) => JSON.stringify(a) === JSON.stringify(b);

export function checker(root) {
  const resolve = (ref) => {
    if (ref === "#") return root;
    const def = ref.startsWith("#/$defs/") && root.$defs?.[ref.slice(8)];
    if (!def) throw new Error(`schema: unknown $ref ${ref}`);
    return def;
  };

  function walk(sc, v, at, bad) {
    const fail = (msg) => bad.push(`${at}: ${msg}`);
    for (const k of Object.keys(sc)) {
      if (!RULES.has(k) && !ANNOTATIONS.has(k)) throw new Error(`schema: keyword ${k} at ${at} is not supported by this checker`);
    }
    if (sc.$ref) walk(resolve(sc.$ref), v, at, bad);
    if ("type" in sc) {
      const types = [].concat(sc.type);
      if (!types.some((t) => isType(v, t))) return fail(`want ${types.join(" or ")}, got ${JSON.stringify(v)}`);
    }
    if ("const" in sc && !same(sc.const, v)) fail(`want ${JSON.stringify(sc.const)}, got ${JSON.stringify(v)}`);
    if (sc.enum && !sc.enum.some((x) => same(x, v))) fail(`${JSON.stringify(v)} is not one of ${JSON.stringify(sc.enum)}`);
    if (kind(v) === "object") {
      for (const r of sc.required ?? []) if (!(r in v)) fail(`missing "${r}"`);
      for (const [k, x] of Object.entries(v)) {
        if (sc.properties && k in sc.properties) walk(sc.properties[k], x, `${at}.${k}`, bad);
        else if (sc.additionalProperties === false) fail(`unexpected key "${k}"`);
      }
    }
    if (Array.isArray(v)) {
      if ("minItems" in sc && v.length < sc.minItems) fail(`${v.length} items, want at least ${sc.minItems}`);
      if ("maxItems" in sc && v.length > sc.maxItems) fail(`${v.length} items, want at most ${sc.maxItems}`);
      if (sc.items) v.forEach((x, i) => walk(sc.items, x, `${at}[${i}]`, bad));
    }
    if (typeof v === "number") {
      if ("minimum" in sc && v < sc.minimum) fail(`${v} is below ${sc.minimum}`);
      if ("maximum" in sc && v > sc.maximum) fail(`${v} is above ${sc.maximum}`);
    }
    if (typeof v === "string") {
      if ("minLength" in sc && [...v].length < sc.minLength) fail(`${JSON.stringify(v)} is shorter than ${sc.minLength}`);
      if ("pattern" in sc && !new RegExp(sc.pattern, "u").test(v)) fail(`${JSON.stringify(v)} does not match ${sc.pattern}`);
      if ("format" in sc) {
        if (sc.format !== "date-time") throw new Error(`schema: format ${sc.format} is not supported by this checker`);
        if (!RFC3339.test(v) || Number.isNaN(Date.parse(v))) fail(`${JSON.stringify(v)} is not an RFC 3339 time`);
      }
    }
    if (sc.oneOf) {
      const why = [];
      let passed = 0;
      sc.oneOf.forEach((alt, i) => {
        const sub = [];
        walk(alt, v, at, sub);
        if (sub.length) why.push(`#${i}: ${sub.join("; ")}`);
        else passed++;
      });
      if (passed !== 1) fail(`matches ${passed} of oneOf, want exactly 1 (${why.join(" | ")})`);
    }
  }

  // check returns every problem of value v against the definition at ref ("#" or "#/$defs/name").
  return (ref, v) => {
    const bad = [];
    walk({ $ref: ref }, v, "$", bad);
    return bad;
  };
}
