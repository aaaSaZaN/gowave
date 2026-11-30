#!/usr/bin/env bun
// Dependency identifiers and attribution are allowed. Other retained identifiers
// are recorded by file and content digest so additions require explicit review.
import { execFileSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import * as fs from 'node:fs'
import * as path from 'node:path'
import allowlist from './branding-allowlist.json'

const root = path.resolve(import.meta.dirname, '..')
const allowlistPath = 'scripts/branding-allowlist.json'
const files = [
    ...new Set(
        execFileSync('git', ['ls-files', '-co', '--exclude-standard', '-z'], { cwd: root })
            .toString()
            .split('\0')
            .filter(Boolean)
    )
].sort()
type BrandingExceptions = Record<string, { count: number; sha256: string }>

const exceptions: BrandingExceptions = {}
for (const file of files) {
    if (
        file === allowlistPath ||
        /(?:^|\/)(?:LICENSE|LICENCE)$/.test(file) ||
        !fs.existsSync(path.join(root, file))
    )
        continue
    const content = fs.readFileSync(path.join(root, file))
    if (content.includes(0)) continue
    const lines = content
        .toString()
        .split(/\r?\n/)
        .filter((line) => {
            const withoutDependencies = line
                .replace(/@remnawave\/[\w-]+/g, '')
                .replace(/\b(?:Get|Update)Remnawave\w*Command\b/g, '')
                .replace(
                    /\bREMNAWAVE_(?:BYPASS_HTTPS_RESTRCTIONS|CLIENT_TYPE_BROWSER|CLIENT_TYPE_HEADER)\b/g,
                    ''
                )
            return /remna/i.test(withoutDependencies)
        })
        .map((line) => line.trim())
    if (lines.length || /remna/i.test(file)) {
        exceptions[file] = {
            count: lines.length,
            sha256: createHash('sha256').update(lines.sort().join('\n')).digest('hex')
        }
        if (process.argv.includes('--inspect')) console.log(`${file}\n${lines.join('\n')}\n`)
    }
}
if (process.argv.includes('--inspect')) process.exit(0)
const allowed: BrandingExceptions = allowlist.files
let failed = false
for (const file of new Set([...Object.keys(exceptions), ...Object.keys(allowed)])) {
    const actual = exceptions[file]
    const expected = allowed[file]
    if (
        !actual ||
        !expected ||
        actual.count !== expected.count ||
        actual.sha256 !== expected.sha256
    ) {
        console.error(
            `${file}: unreviewed legacy references or stale exception; inspect with --inspect`
        )
        failed = true
    }
}
if (failed) process.exit(1)
console.log(
    'Branding references match reviewed dependency, attribution, and compatibility exceptions.'
)
