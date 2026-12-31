import type { Catalog, Plan, SourceKind } from './templates'

type Binding = Pick<Catalog['profiles'][number], 'templateUuid' | 'variablesUuid'>
type ProfileNodes = { uuid: string; nodes: readonly { uuid: string }[] }

export function sourceUsage(
    kind: SourceKind,
    bindings: ReadonlyMap<string, Binding>,
    profiles: readonly ProfileNodes[]
) {
    const nodes = new Map(profiles.map((profile) => [profile.uuid, profile.nodes]))
    const usage = new Map<string, { profiles: number; nodes: Set<string> }>()
    // The catalog owns the links, even while the list of nodes is being refreshed.
    for (const [uuid, binding] of bindings) {
        const id = kind === 'template' ? binding.templateUuid : binding.variablesUuid
        if (!id) continue
        const entry = usage.get(id) ?? { profiles: 0, nodes: new Set<string>() }
        entry.profiles++
        for (const node of nodes.get(uuid) ?? []) entry.nodes.add(node.uuid)
        usage.set(id, entry)
    }
    return usage
}

export function targets(profiles: readonly Pick<Plan['profiles'][number], 'name' | 'nodes'>[]) {
    const seen = new Set<string>()
    return profiles.flatMap((profile) =>
        profile.nodes.flatMap((node) => {
            if (!node.selected || seen.has(node.uuid)) return []
            seen.add(node.uuid)
            return [{ ...node, profile: profile.name }]
        })
    )
}
