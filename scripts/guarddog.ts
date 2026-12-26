function packages(lock: string): Set<string> {
    const { packages } = Bun.JSONC.parse(lock) as { packages: Record<string, string[]> }
    const result = new Set<string>()
    for (const [resolved, registry] of Object.values(packages)) {
        // Use the resolved name, including for aliases and nested dependencies.
        if (
            registry !== '' ||
            !resolved ||
            !/^(@[\w.-]+\/)?[\w][\w.-]*@\d+\.\d+\.\d+[\w.+-]*$/.test(resolved)
        ) {
            throw new Error(`Unsupported Bun resolution: ${resolved}`)
        }
        result.add(resolved)
    }
    return result
}

function modules(sum: string): Set<string> {
    const result = new Set<string>()
    for (const line of sum.trim().split('\n')) {
        const [name, version] = line.split(' ')
        if (!name || !version) throw new Error('Invalid go.sum entry')
        if (!version.endsWith('/go.mod')) result.add(`${name}@${version}`)
    }
    return result
}

let scanned = 0
for (const [path, ecosystem, parse] of [
    ['backend/go.sum', 'go', modules],
    ['frontend/bun.lock', 'npm', packages]
] as const) {
    // The first parent of GitHub’s PR merge commit is the tested base revision.
    const previous = parse(await Bun.$`git show HEAD^1:${path}`.quiet().text())
    for (const dependency of parse(await Bun.file(path).text())) {
        if (previous.has(dependency)) continue
        const at = dependency.lastIndexOf('@')
        console.log(`Scanning ${dependency}`)
        const report =
            await Bun.$`guarddog ${ecosystem} scan ${dependency.slice(0, at)} --version ${dependency.slice(at + 1)} --output-format json`.quiet()
        const { issues, errors, results, risk_score } = report.json() as {
            issues: number
            errors: Record<string, unknown>
            results: Record<string, object | null>
            risk_score: { score: number }
        }
        // GuardDog reports download failures in JSON and counts ordinary capabilities as issues.
        const findings = Object.entries(results ?? {})
            .filter(([, value]) => value !== null && Object.keys(value).length > 0)
            .map(([rule]) => rule)
        if (findings.length) console.log('Matched rules', findings)
        if (
            !errors ||
            Object.keys(errors).length ||
            risk_score?.score !== 0 ||
            !results ||
            !Object.keys(results).length ||
            (issues !== 0 && !findings.length) ||
            findings.some((rule) => !rule.startsWith('capability-'))
        ) {
            console.error({ errors, risk_score })
            throw new Error(`GuardDog did not clear ${dependency}`)
        }
        scanned++
    }
}
if (!scanned) throw new Error('No new package versions found to scan')
