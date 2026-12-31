<script module lang="ts">
    export interface XrayCheck {
        time: string
        error: string | null
    }
</script>

<script lang="ts">
    import type { getXrayValidatorState } from '@shared/utils/xray/validator'
    import { locale } from '../i18n.svelte'
    import Button from '../ui/Button.svelte'

    let {
        validator,
        result,
        retry
    }: {
        validator: ReturnType<typeof getXrayValidatorState>
        result?: XrayCheck | undefined
        retry: () => void
    } = $props()
    const t = $derived(locale.t)
    const ready = $derived(validator.status === 'ready')
</script>

<section
    class={['status', { invalid: !ready || result?.error !== null, wasm: !ready }]}
    aria-label="Gowave Checker"
>
    {#if validator.status === 'idle' || validator.status === 'loading'}
        <p class="loading" role="status">
            <span class="loading-spinner" aria-hidden="true"></span>
            <code
                >{t('xray-checker.loading', {
                    progress: validator.status === 'loading' ? validator.progress : 0
                })}</code
            >
        </p>
    {:else if validator.status === 'failed'}
        <p role="alert"><code>{t('xray-checker.unavailable')}</code></p>
        <Button size="compact-xs" color="red" variant="light" onclick={retry}>
            {t('restart-node-button.feature.restart')}
        </Button>
    {:else if !result}
        <p role="status">{t('xray-checker.validating')}</p>
    {:else}
        <p role={result.error === null ? 'status' : 'alert'}>
            <time dir="ltr">{result.time}</time> | {result.error ?? t('xray-checker.valid')}
        </p>
    {/if}
</section>

<style>
    .status {
        display: flex;
        align-items: center;
        flex-wrap: wrap;
        flex: none;
        gap: var(--mantine-spacing-xs);
        min-width: 0;
        min-height: 46px;
        max-height: 30%;
        overflow-y: auto;
        padding: var(--mantine-spacing-xs) var(--mantine-spacing-md);
        border-top: 1px solid rgb(var(--gw-teal-rgb, 51, 171, 132));
        background: rgba(var(--gw-teal-rgb, 51, 171, 132), 0.1);
        color: var(--mantine-color-text);
    }
    .status.invalid {
        border-color: rgb(var(--gw-red-rgb, 241, 65, 65));
        background: rgba(var(--gw-red-rgb, 241, 65, 65), 0.1);
    }
    .status p {
        margin: 0;
        color: inherit;
        font-size: 0.9rem;
        line-height: var(--mantine-line-height-md);
        overflow-wrap: anywhere;
        white-space: pre-wrap;
    }
    .status.wasm {
        min-height: min-content;
        gap: var(--mantine-spacing-sm);
    }
    .wasm code {
        font-family: var(--mantine-font-family-monospace);
        font-size: 0.9rem;
    }
    .loading {
        display: inline-flex;
        align-items: center;
        gap: var(--mantine-spacing-xs);
    }
    .loading > span {
        --spinner-size: 18px;
        flex: none;
    }
</style>
