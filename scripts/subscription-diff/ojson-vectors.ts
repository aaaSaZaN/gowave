// Regenerates backend/internal/subtpl/ojson/testdata/vectors.json:
//   bun scripts/subscription-diff/ojson-vectors.ts $UPSTREAM_DIR > backend/internal/subtpl/ojson/testdata/vectors.json
import { createRequire } from 'node:module'
import { join } from 'node:path'
import { upstreamDirectory } from './load-upstream.ts'

const require = createRequire(join(upstreamDirectory(process.argv[2]), 'package.json'))
const lodash = require('lodash') as {
    toPath(path: string): string[]
    set(target: object, path: string, value: number): void
    unset(target: object, path: string): void
}
const cases = []
for (const p of ['a.b[0].c', "a['b.c'].d", 'a[0][1]', '.a', 'a..b', 'a[]b', 'x["q\\"z"]'])
    cases.push({ op: 'toPath', path: p, out: lodash.toPath(p) })
const set = (obj: object, path: string, v: number) => {
    const o = structuredClone(obj)
    lodash.set(o, path, v)
    return JSON.stringify(o)
}
for (const [obj, path] of [
    [{}, 'a.b.c'],
    [{}, 'a[0].b'],
    [{ a: 5 }, 'a.b'],
    [{ a: [1] }, 'a[3]'],
    [{ a: { x: 1 } }, 'a.y'],
    [{}, 'a.0.b']
] satisfies [object, string][])
    cases.push({ op: 'set', obj, path, out: set(obj, path, 7) })
const unset = (obj: object, path: string) => {
    const o = structuredClone(obj)
    lodash.unset(o, path)
    return JSON.stringify(o)
}
for (const [obj, path] of [
    [{ a: { b: 1, c: 2 } }, 'a.b'],
    [{ a: [1, 2, 3] }, 'a[1]'],
    [{ a: 1 }, 'x.y']
] satisfies [object, string][])
    cases.push({ op: 'unset', obj, path, out: unset(obj, path) })
for (const v of [{ a: '<&> ', b: [1, 1.5, 1e21, 1e-7, -0.000001, null], c: { d: '\u0001"\\' } }])
    cases.push({
        op: 'stringify',
        obj: v,
        out: JSON.stringify(v),
        out2: JSON.stringify(v, null, 2)
    })
console.log(JSON.stringify(cases, null, 1))
