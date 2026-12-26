// Read-only workflow_run policy. All decisions use GitHub's data for the tested SHA.
const repo = process.env['GITHUB_REPOSITORY']
const bot = 'dependabot[bot]'

async function api<T>(path: string): Promise<T> {
    return (await Bun.$`gh api repos/${repo}/${path}`.quiet()).json() as T
}

interface Pull {
    number: number
    draft: boolean
    user: { login: string }
    head: { sha: string; repo: { full_name: string } }
}

interface Commit {
    author: { login: string } | null
    committer: { login: string } | null
    parents: unknown[]
    commit: { verification: { verified: boolean }; message: string }
    files: { filename: string; status: string }[]
}

function eligible(commit: Commit, go: boolean): boolean {
    const paths = go
        ? ['backend/go.mod', 'backend/go.sum']
        : ['frontend/package.json', 'frontend/bun.lock']
    if (
        commit.author?.login !== bot ||
        commit.committer?.login !== 'web-flow' ||
        !commit.commit.verification.verified ||
        commit.parents.length !== 1 ||
        !commit.files.length ||
        !commit.files.every((file) => file.status === 'modified' && paths.includes(file.filename))
    )
        return false

    // Dependabot signs this YAML in the commit. PR titles, bodies and labels are editable.
    const yaml = commit.commit.message.split('\n---\n').at(-1)?.split('\n...\n')[0]
    if (!yaml?.startsWith('updated-dependencies:')) return false
    const metadata = Bun.YAML.parse(yaml) as Record<string, unknown>
    const updates = metadata['updated-dependencies']
    return (
        Array.isArray(updates) &&
        updates.length > 0 &&
        updates.every(
            (update: Record<string, unknown>) =>
                update['dependency-group'] === (go ? 'gomod-dependencies' : 'bun-dependencies') &&
                (update['update-type'] === 'version-update:semver-minor' ||
                    update['update-type'] === 'version-update:semver-patch')
        )
    )
}

async function checkCodeQL(sha: string) {
    // Push and pull_request analyses share a SHA. Only the PR run tests the merge.
    for (let attempt = 0; attempt < 40; attempt++) {
        const {
            workflow_runs: [run]
        } = await api<{ workflow_runs: { conclusion: string | null }[] }>(
            `actions/workflows/codeql.yml/runs?event=pull_request&head_sha=${sha}&per_page=1`
        )
        if (run?.conclusion && run.conclusion !== 'success')
            throw new Error('CodeQL workflow failed')
        if (run?.conclusion === 'success') {
            // Successful analysis/upload alone does not mean the findings check passed.
            const { check_runs } = await api<{
                check_runs: { app: { slug: string }; conclusion: string | null }[]
            }>(`commits/${sha}/check-runs?check_name=CodeQL`)
            const result = check_runs.find((check) => check.app.slug === 'github-advanced-security')
            if (result?.conclusion === 'success') return
            if (result?.conclusion) throw new Error('CodeQL did not clear this change')
        }
        await Bun.sleep(15000)
    }
    throw new Error('Timed out waiting for CodeQL')
}

async function verify() {
    const {
        workflow_run: { id, head_branch: branch, head_sha: sha }
    } = (await Bun.file(process.env['GITHUB_EVENT_PATH'] ?? '').json()) as {
        workflow_run: { id: number; head_branch: string; head_sha: string }
    }
    const owner = repo?.split('/')[0]
    const pulls = await api<Pull[]>(
        `pulls?state=open&base=main&head=${owner}:${encodeURIComponent(branch)}`
    )
    const [pr] = pulls
    if (
        pulls.length !== 1 ||
        !pr ||
        pr.draft ||
        pr.user.login !== bot ||
        pr.head.repo.full_name !== repo ||
        pr.head.sha !== sha
    )
        return

    const { commits, changed_files } = await api<{ commits: number; changed_files: number }>(
        `pulls/${pr.number}`
    )
    const commit = await api<Commit>(`commits/${sha}`)
    if (
        commits !== 1 ||
        changed_files !== commit.files.length ||
        !eligible(commit, branch.startsWith('dependabot/go_modules/'))
    ) {
        console.log('Leaving this update for manual review')
        return
    }

    // Skipped jobs do not fail a workflow.
    const { jobs } = await api<{ jobs: { name: string; conclusion: string }[] }>(
        `actions/runs/${id}/jobs`
    )
    if (
        ![
            'GuardDog',
            'Backend (',
            'Frontend (',
            'security / Go vulnerability check',
            'security / Docker image ('
        ].every((prefix) => jobs.some((job) => job.name.startsWith(prefix))) ||
        !jobs.every((job) => job.conclusion === 'success')
    )
        throw new Error('Required CI checks did not pass')
    await checkCodeQL(sha)
    console.log(`Verified PR #${pr.number} at ${sha}`)
    await Bun.write(process.env['GITHUB_OUTPUT'] ?? '', `number=${pr.number}\n`)
}

await verify()
