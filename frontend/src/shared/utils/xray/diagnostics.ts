import { findNodeAtLocation, parseTree } from 'jsonc-parser'
import type { editor, IPosition } from 'monaco-editor'
import { prepareXrayConfig } from './prepare-config'

interface Issue {
    path: (string | number)[]
    message: string
}

export function diagnoseXray(
    text: string,
    snippets: ReadonlyMap<string, unknown>,
    validate: (config: string) => string
) {
    const prepared = prepareXrayConfig(text, snippets)
    if ('error' in prepared) return { error: prepared.error, issues: [] }
    const issues: Issue[] = JSON.parse(validate(prepared.config))
    const error = issues
        .map(({ path, message }) => (path.length ? `${path.join('.')}: ${message}` : message))
        .join('\n')
    return {
        error: error || null,
        issues: issues.map(({ path, message }) => ({ path: prepared.sourcePath(path), message }))
    }
}

export function xrayMarkers(
    model: { getValue(): string; getPositionAt(offset: number): IPosition },
    issues: Issue[],
    severity: editor.IMarkerData['severity']
): editor.IMarkerData[] {
    if (!issues.length) return []
    const root = parseTree(model.getValue())
    if (!root) return []
    return issues.map(({ path, message }) => {
        // Missing required fields have no token. Mark their nearest existing parent.
        let node = root
        for (const key of path) {
            const child = findNodeAtLocation(node, [key])
            if (!child) break
            node = child
        }
        const start = model.getPositionAt(node.offset)
        const end = model.getPositionAt(node.offset + node.length)
        return {
            severity,
            message,
            startLineNumber: start.lineNumber,
            startColumn: start.column,
            endLineNumber: end.lineNumber,
            endColumn: end.column
        }
    })
}
