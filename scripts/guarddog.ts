function packages(lock: string): Map<string, string> {
    const { packages } = Bun.JSONC.parse(lock) as { packages: Record<string, string[]> }
    const result = new Map<string, string>()
    for (const [slot, [resolved, registry]] of Object.entries(packages)) {
        // Match nested versions by lockfile slot, but scan the resolved name even for aliases.
        if (
            registry !== '' ||
            !resolved ||
            !/^(@[\w.-]+\/)?[\w][\w.-]*@\d+\.\d+\.\d+[\w.+-]*$/.test(resolved)
        ) {
            throw new Error(`Unsupported Bun resolution: ${resolved}`)
        }
        result.set(slot, resolved)
    }
    return result
}

function modules(sum: string): Map<string, string> {
    const result = new Map<string, string>()
    const ambiguous = new Set<string>()
    for (const line of sum.trim().split('\n')) {
        const [name, version] = line.split(' ')
        if (!name || !version) throw new Error('Invalid go.sum entry')
        if (version.endsWith('/go.mod')) continue
        // Keep all versions, but only pair by module name when the version is unique.
        const first = result.get(name)
        if (first) {
            ambiguous.add(name)
            result.delete(name)
            result.set(first, first)
        }
        const dependency = `${name}@${version}`
        result.set(ambiguous.has(name) ? dependency : name, dependency)
    }
    return result
}

function object(value: unknown): value is Record<string, unknown> {
    return typeof value === 'object' && value !== null && !Array.isArray(value)
}

function fingerprints(rule: string, value: unknown, dependency: string): string[] {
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
        // Go archive paths include the module version. Unrelated edits can move a match.
        const path = finding['location'].replace(/:\d+$/, '')
        const file = path.startsWith(`${dependency}/`) ? path.slice(dependency.length + 1) : path
        return JSON.stringify([rule, file, finding['code'], finding['match']])
    })
}

async function scan(ecosystem: string, dependency: string) {
    const at = dependency.lastIndexOf('@')
    console.log(`Scanning ${dependency}`)
    const report: unknown = (
        await Bun.$`guarddog ${ecosystem} scan ${dependency.slice(0, at)} --version ${dependency.slice(at + 1)} --output-format json`.quiet()
    ).json()
    if (!object(report)) throw new Error('Invalid GuardDog report')
    const { issues, errors, results, risk_score } = report
    const score = object(risk_score) && risk_score['score']
    if (
        !object(errors) ||
        Object.keys(errors).length ||
        !object(results) ||
        !Object.keys(results).length ||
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
    const findings = Object.entries(results).flatMap(([rule, value]) =>
        fingerprints(rule, value, dependency)
    )
    if ((issues > 0 || score > 0) && !findings.length)
        throw new Error(`Missing findings for ${dependency}`)
    return { score, issues, findings }
}

async function checkUpdate(ecosystem: string, dependency: string, prior: string | undefined) {
    const current = await scan(ecosystem, dependency)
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
        for (const finding of added) console.error(`New finding in ${dependency}: ${finding}`)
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
    const known = new Set(previous.values())
    const updates = new Map<string, string | undefined>()
    for (const [slot, dependency] of parse(await Bun.file(path).text())) {
        if (known.has(dependency)) continue
        const prior = previous.get(slot)
        const name = dependency.slice(0, dependency.lastIndexOf('@') + 1)
        // Never borrow a baseline from another package or choose between conflicting slots.
        updates.set(
            dependency,
            prior?.startsWith(name) &&
                (!updates.has(dependency) || updates.get(dependency) === prior)
                ? prior
                : undefined
        )
    }
    scanned += updates.size
    // Share the iterator to bound concurrent downloads and archive extraction on CI.
    const pending = updates.entries()
    async function worker() {
        for (const [dependency, prior] of pending) {
            try {
                await checkUpdate(ecosystem, dependency, prior)
            } catch (error) {
                blocked.push(dependency)
                console.error(
                    `GuardDog failed for ${dependency}`,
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
