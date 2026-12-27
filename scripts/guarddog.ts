import { tmpdir } from 'node:os'
import reviews from './guarddog-reviews.json'

interface Dependency {
    id: string
    integrity: string
}

const reviewed: Record<string, { reason: string; sha256: string }> = reviews

function packages(lock: string): Map<string, Dependency> {
    const { packages } = Bun.JSONC.parse(lock) as { packages: Record<string, string[]> }
    const result = new Map<string, Dependency>()
    for (const [slot, [resolved, registry, , integrity]] of Object.entries(packages)) {
        // Match nested versions by lockfile slot, but scan the resolved name even for aliases.
        if (
            registry !== '' ||
            !resolved ||
            !integrity ||
            !/^(@[\w.-]+\/)?[\w][\w.-]*@\d+\.\d+\.\d+[\w.+-]*$/.test(resolved)
        ) {
            throw new Error(`Unsupported Bun resolution: ${resolved}`)
        }
        result.set(slot, { id: resolved, integrity })
    }
    return result
}

function modules(sum: string): Map<string, Dependency> {
    const result = new Map<string, Dependency>()
    const ambiguous = new Set<string>()
    for (const line of sum.trim().split('\n')) {
        const [name, version, integrity] = line.split(' ')
        if (!name || !version || !integrity) throw new Error('Invalid go.sum entry')
        if (version.endsWith('/go.mod')) continue
        // Keep all versions, but only pair by module name when the version is unique.
        const first = result.get(name)
        if (first) {
            ambiguous.add(name)
            result.delete(name)
            result.set(first.id, first)
        }
        const dependency = `${name}@${version}`
        result.set(ambiguous.has(name) ? dependency : name, { id: dependency, integrity })
    }
    return result
}

function object(value: unknown): value is Record<string, unknown> {
    return typeof value === 'object' && value !== null && !Array.isArray(value)
}

function fingerprints(rule: string, value: unknown): string[] {
    if (value === null || (object(value) && !Object.keys(value).length)) return []
    if (typeof value === 'string') {
        // A rebuilt executable changes digest. Keep the binary name, format and multiplicity.
        const evidence = rule === 'bundled_binary' ? value.replace(/^[a-f0-9]{64}: /gm, '') : value
        return [JSON.stringify([rule, evidence])]
    }
    if (!Array.isArray(value)) throw new Error(`Unexpected GuardDog result for ${rule}`)
    return value.map((finding: unknown) => {
        if (
            !object(finding) ||
            typeof finding['location'] !== 'string' ||
            typeof finding['code'] !== 'string' ||
            typeof finding['match'] !== 'string'
        )
            throw new Error(`Invalid GuardDog finding for ${rule}`)
        // Unrelated edits can move a match.
        const file = finding['location'].replace(/:\d+$/, '')
        return JSON.stringify([rule, file, finding['code'], finding['match']])
    })
}

async function scanGo({ id, integrity }: Dependency): Promise<unknown> {
    // GuardDog mistakes ZIPs inside Go testdata for duplicate archive trailers.
    // Scan the files Go actually installs and keep metadata rules enabled.
    const mod: unknown = (await Bun.$`go mod download -json ${id}`.quiet()).json()
    if (
        !object(mod) ||
        mod['Sum'] !== integrity ||
        typeof mod['Dir'] !== 'string' ||
        typeof mod['Path'] !== 'string' ||
        typeof mod['Version'] !== 'string' ||
        `${mod['Path']}@${mod['Version']}` !== id
    )
        throw new Error(`Go module does not match go.sum for ${id}`)
    const metadata = Bun.file(`${tmpdir()}/guarddog-${crypto.randomUUID()}.json`)
    await metadata.write(JSON.stringify({ name: mod['Path'], version: mod['Version'] }))
    try {
        return (
            await Bun.$`guarddog go scan ${mod['Dir']} --metadata ${metadata.name} --output-format json`.quiet()
        ).json()
    } finally {
        await metadata.delete()
    }
}

async function scan(ecosystem: string, pkg: Dependency) {
    const dependency = pkg.id
    const at = dependency.lastIndexOf('@')
    console.log(`Scanning ${dependency}`)
    const report: unknown =
        ecosystem === 'go'
            ? await scanGo(pkg)
            : (
                  await Bun.$`guarddog npm scan ${dependency.slice(0, at)} --version ${dependency.slice(at + 1)} --output-format json`.quiet()
              ).json()
    if (!object(report)) throw new Error('Invalid GuardDog report')
    const { issues, errors, results, risk_score } = report
    const score = object(risk_score) && risk_score['score']
    if (
        !object(errors) ||
        Object.keys(errors).length ||
        !object(results) ||
        !Object.keys(results).length ||
        (ecosystem === 'go' && !Object.hasOwn(results, 'typosquatting')) ||
        typeof issues !== 'number' ||
        !Number.isSafeInteger(issues) ||
        issues < 0 ||
        typeof score !== 'number' ||
        !Number.isFinite(score) ||
        score < 0 ||
        score > 10
    ) {
        console.error({ errors, risk_score })
        throw new Error(`Incomplete scan of ${dependency}`)
    }
    const findings = Object.entries(results)
        .flatMap(([rule, value]) => fingerprints(rule, value))
        .sort()
    if ((issues > 0 || score > 0) && !findings.length)
        throw new Error(`Missing findings for ${dependency}`)
    return { score, issues, findings }
}

async function checkUpdate(ecosystem: string, pkg: Dependency, prior: Dependency | undefined) {
    const dependency = pkg.id
    const current = await scan(ecosystem, pkg)
    if (!current.findings.length) return
    const base = prior ? await scan(ecosystem, prior) : { score: 0, issues: 0, findings: [] }
    // Consume each old match once so repeated occurrences are also detected.
    const remaining = new Map<string, number>()
    for (const finding of base.findings) remaining.set(finding, (remaining.get(finding) ?? 0) + 1)
    const added = current.findings.filter((finding) => {
        const count = remaining.get(finding)
        if (!count) return true
        remaining.set(finding, count - 1)
        return false
    })
    console.log(
        `${dependency}: score ${base.score} -> ${current.score}, issues ${base.issues} -> ${current.issues}`
    )
    if (current.score > base.score || current.issues > base.issues || added.length) {
        for (const finding of added) console.log(`New finding in ${dependency}: ${finding}`)
        // A review covers only this lockfile transition and both complete, normalized scans.
        const sha256 = new Bun.CryptoHasher('sha256')
            .update(JSON.stringify([ecosystem, prior, pkg, base, current]))
            .digest('hex')
        const review = reviewed[dependency]
        if (review?.sha256 === sha256) {
            console.log(`Reviewed ${dependency}: ${review.reason}`)
            return
        }
        console.error(`Review required for ${dependency} (sha256 ${sha256})`)
        throw new Error(`GuardDog did not clear ${dependency}`)
    }
}

let scanned = 0
const blocked: string[] = []
for (const [path, ecosystem, parse] of [
    ['backend/go.sum', 'go', modules],
    ['frontend/bun.lock', 'npm', packages]
] as const) {
    // The first parent of GitHub’s PR merge commit is the tested base revision.
    const previous = parse(await Bun.$`git show HEAD^1:${path}`.quiet().text())
    const known = new Set(Array.from(previous.values(), (pkg) => pkg.id))
    const updates = new Map<string, { pkg: Dependency; prior: Dependency | undefined }>()
    for (const [slot, pkg] of parse(await Bun.file(path).text())) {
        if (known.has(pkg.id)) continue
        const prior = previous.get(slot)
        const name = pkg.id.slice(0, pkg.id.lastIndexOf('@') + 1)
        const existing = updates.get(pkg.id)
        if (existing && existing.pkg.integrity !== pkg.integrity)
            throw new Error(`Conflicting integrity for ${pkg.id}`)
        // Never borrow a baseline from another package or choose between conflicting slots.
        updates.set(pkg.id, {
            pkg,
            prior:
                prior?.id.startsWith(name) && (!existing || existing.prior?.id === prior.id)
                    ? prior
                    : undefined
        })
    }
    scanned += updates.size
    // Share the iterator to bound concurrent downloads and archive extraction on CI.
    const pending = updates.values()
    async function worker() {
        for (const { pkg, prior } of pending) {
            try {
                await checkUpdate(ecosystem, pkg, prior)
            } catch (error) {
                blocked.push(pkg.id)
                console.error(
                    `GuardDog failed for ${pkg.id}`,
                    error instanceof Error ? error.message : error
                )
            }
        }
    }
    await Promise.all([worker(), worker(), worker()])
}
if (!scanned) throw new Error('No new package versions found to scan')
if (blocked.length)
    throw new Error(
        `GuardDog blocked ${blocked.length} of ${scanned} updates: ${blocked.join(', ')}`
    )
