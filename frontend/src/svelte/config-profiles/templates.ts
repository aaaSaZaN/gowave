import { instance } from '@shared/api/axios'
import { handleRequestError } from '@shared/api/helpers/handler-request-error'
import { requestResponse } from '@shared/api/request-response'
import { generateDefaultXrayConfig } from '@shared/utils/xray/default-config'
import { queryOptions } from '@tanstack/svelte-query'
import { z } from 'zod'

const base = '/api/profile-templates'
const metadata = z.object({ uuid: z.string(), name: z.string(), revision: z.string() })
const binding = metadata.extend({
    templateUuid: z.string().nullable(),
    variablesUuid: z.string().nullable()
})
const catalog = z.object({
    templates: metadata.array(),
    variables: metadata.array(),
    profiles: binding.array()
})
const node = z.object({
    uuid: z.string(),
    name: z.string(),
    disabled: z.boolean(),
    selected: z.boolean()
})
const config = z.looseObject({})
const change = z.object({
    uuid: z.string(),
    name: z.string(),
    before: config,
    config,
    computed: config,
    changed: z.boolean(),
    nodes: node.array(),
    removed: z.string().array(),
    hosts: z.string().array(),
    squads: z.string().array()
})
const plan = z.object({
    uuid: z.string(),
    token: z.string(),
    operation: z.string(),
    destructive: z.boolean(),
    profiles: change.array()
})
const task = z.object({ uuid: z.string(), state: z.string(), error: z.string() })
export type Catalog = z.infer<typeof catalog>
export type Plan = z.infer<typeof plan>
export type SourceKind = 'template' | 'variables'
export interface Selection {
    kind: SourceKind | 'profile'
    uuid?: string
    name?: string
}
export interface Draft extends Selection {
    revision: string
    name: string
    source: string
    templateUuid: string
    variablesUuid: string
}

export const catalogQuery = queryOptions({
    queryKey: ['configProfiles', 'sources'],
    queryFn: ({ signal }) =>
        requestResponse({ url: base, signal }, z.object({ response: catalog })).catch(
            handleRequestError
        )
})

function path(kind: SourceKind): string {
    return kind === 'template' ? base : '/api/profile-variables'
}

export async function makeDraft(selection: Selection, data: Catalog): Promise<Draft> {
    const { kind, uuid } = selection
    const draft: Draft = {
        ...selection,
        name: selection.name ?? '',
        source: '',
        revision: '',
        templateUuid: '',
        variablesUuid: ''
    }
    if (kind === 'profile') {
        const profile = data.profiles.find((p) => p.uuid === uuid)
        if (uuid && !profile) throw new Error('Profile not found')
        if (profile)
            return {
                ...draft,
                name: profile.name,
                revision: profile.revision,
                templateUuid: profile.templateUuid ?? '',
                variablesUuid: profile.variablesUuid ?? ''
            }
        return draft
    }
    if (uuid) {
        const item = await requestResponse(
            { url: `${path(kind)}/${uuid}` },
            z.object({ response: metadata.extend({ source: z.string() }) })
        ).catch(handleRequestError)
        return { ...draft, ...item }
    }
    draft.source =
        kind === 'variables'
            ? JSON.stringify({ tag: 'DE-01', port: 443 }, null, 2)
            : JSON.stringify(generateDefaultXrayConfig(), null, 2)
                  .replace(/"Shadowsocks_\d+"/, '{{ json .Vars.tag }}')
                  .replace('"port": 1234', '"port": {{ .Vars.port }}')
    return draft
}

export function removeSource(kind: SourceKind, item: z.infer<typeof metadata>) {
    return instance
        .delete(`${path(kind)}/${item.uuid}`, { params: { revision: item.revision } })
        .catch(handleRequestError)
}

export function render(draft: Draft, token = '', confirmRemoval = false) {
    return requestResponse(
        {
            url: base + (token ? '/apply' : '/preview'),
            method: 'POST',
            data: { ...draft, token, confirmRemoval }
        },
        z.object({ response: plan })
    ).catch(handleRequestError)
}

export function operationQuery(id: string) {
    return queryOptions({
        queryKey: ['profileApplication', id],
        queryFn: ({ signal }) =>
            requestResponse(
                { url: `${base}/operations/${id}`, signal },
                z.object({ response: task.array() })
            ).catch(handleRequestError)
    })
}

export function targets(plan: Plan) {
    return plan.profiles.flatMap((profile) =>
        profile.nodes
            .filter((node) => node.selected)
            .map((node) => ({ ...node, profile: profile.name }))
    )
}
