<script lang="ts">
    import { onMount } from 'svelte'
    import { editorTheme } from '../editor/editor-theme'
    import { theme } from '../theme.svelte'

    let { before, after }: { before: string; after: string } = $props()
    let container: HTMLDivElement
    let error = $state('')
    onMount(() => {
        let active = true
        let dispose: (() => void) | undefined
        void import('@shared/utils/setup-monaco/setup-monaco')
            .then(({ monaco }) => {
                if (!active) return
                const original = monaco.editor.createModel(before, 'json')
                const modified = monaco.editor.createModel(after, 'json')
                const editor = monaco.editor.createDiffEditor(container, {
                    readOnly: true,
                    automaticLayout: true,
                    renderSideBySide: container.clientWidth > 760,
                    minimap: { enabled: false },
                    theme: editorTheme(monaco.editor, theme.scheme, theme.palettes[theme.scheme])
                })
                editor.setModel({ original, modified })
                dispose = () => {
                    editor.dispose()
                    original.dispose()
                    modified.dispose()
                }
            })
            .catch((e: unknown) => {
                error = String(e)
            })
        return () => {
            active = false
            dispose?.()
        }
    })
</script>
{#if error}
    <p role="alert">{error}</p>
{/if}
<div class="diff" bind:this={container} dir="ltr"></div>
<style>
    .diff {
        flex: 1;
        min-height: 0;
        width: 100%;
        min-width: 0;
    }
</style>
