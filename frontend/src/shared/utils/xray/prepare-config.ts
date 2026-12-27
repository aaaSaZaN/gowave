import { isRecord } from '@shared/lib/guards'
import consola from '@shared/lib/logger'

const PROTECTED_ROOT_KEYS = new Set(['api', 'inbounds', 'metrics', 'snippets', 'stats'])
type Path = (string | number)[]

function expandArray(
    parent: Record<string, unknown>,
    key: string,
    snippets: ReadonlyMap<string, unknown>
): ((path: Path) => Path) | undefined {
    const entries = parent[key]
    if (!Array.isArray(entries)) return undefined
    const origins: { index: number; snippet: boolean }[] = []
    const expanded: unknown[] = []
    for (const [index, item] of entries.entries()) {
        const name = isRecord(item) ? item['snippet'] : undefined
        if (typeof name !== 'string') {
            origins.push({ index, snippet: false })
            expanded.push(item)
            continue
        }
        const snippet = snippets.get(name)
        if (!snippet) {
            consola.error(`Snippet ${name} not found`)
            continue
        }
        for (const part of Array.isArray(snippet) ? snippet : [snippet]) {
            origins.push({ index, snippet: true })
            expanded.push(part)
        }
    }
    parent[key] = expanded
    return (path) => {
        const [index, ...rest] = path
        const origin = typeof index === 'number' ? origins[index] : undefined
        if (!origin) return path
        return origin.snippet ? [origin.index, 'snippet'] : [origin.index, ...rest]
    }
}

export function prepareXrayConfig(
    text: string,
    snippets: ReadonlyMap<string, unknown>
): { config: string; sourcePath: (path: Path) => Path } | { error: string } {
    let config: unknown
    try {
        config = JSON.parse(text)
    } catch {
        return { error: 'Invalid JSON.' }
    }
    if (!isRecord(config)) return { error: 'Config must be a JSON object.' }

    const names = config['snippets']
    delete config['snippets']
    const roots = new Map<string, number>()
    if (Array.isArray(names)) {
        const explicit = new Set(Object.keys(config))
        for (const [index, name] of names.entries()) {
            if (typeof name !== 'string') continue
            const snippet = snippets.get(name)
            if (!snippet) {
                consola.error(`Snippet ${name} not found`)
                continue
            }
            for (const part of Array.isArray(snippet) ? snippet : [snippet]) {
                if (!isRecord(part)) continue
                for (const [key, value] of Object.entries(part)) {
                    if (
                        PROTECTED_ROOT_KEYS.has(key) ||
                        explicit.has(key) ||
                        key in Object.prototype
                    )
                        continue
                    config[key] = value
                    roots.set(key, index)
                }
            }
        }
    }
    const outbounds = expandArray(config, 'outbounds', snippets)
    const routing = config['routing']
    let rules: ReturnType<typeof expandArray>
    let balancers: ReturnType<typeof expandArray>
    if (isRecord(routing)) {
        // Routing may come directly from a shared snippet.
        const copy = { ...routing }
        rules = expandArray(copy, 'rules', snippets)
        balancers = expandArray(copy, 'balancers', snippets)
        config['routing'] = copy
    }

    // The checker sees expanded arrays. Point diagnostics back at the original reference or entry.
    function sourcePath(path: Path): Path {
        const [root, child] = path
        if (typeof root !== 'string') return path
        const index = roots.get(root)
        if (index !== undefined) return ['snippets', index]
        if (root === 'outbounds' && outbounds) return [root, ...outbounds(path.slice(1))]
        if (root !== 'routing') return path
        if (child === 'rules' && rules) return [root, child, ...rules(path.slice(2))]
        if (child === 'balancers' && balancers) return [root, child, ...balancers(path.slice(2))]
        return path
    }
    return { config: JSON.stringify(config), sourcePath }
}
