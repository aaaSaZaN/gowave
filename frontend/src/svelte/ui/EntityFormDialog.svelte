<script lang="ts">
    import type { Snippet } from 'svelte'
    import { locale } from '../i18n.svelte'
    import Button from './Button.svelte'
    import Overlay from './Overlay.svelte'

    let {
        mode,
        pending,
        disabled = false,
        submit,
        close,
        children
    }: {
        mode: 'create' | 'name' | 'tags'
        pending: boolean
        disabled?: boolean
        submit: () => void
        close: () => void
        children: Snippet
    } = $props()

    const t = $derived(locale.t)
    let dialog: ReturnType<typeof Overlay>

    export function dismiss(): void {
        dialog.dismiss()
    }
</script>

<Overlay
    bind:this={dialog}
    title={mode === 'create'
        ? t('common.field.creation')
        : mode === 'name'
          ? t('common.action.rename')
          : t('common.field.tags')}
    icon={mode === 'create' ? 'TbNewSection' : mode === 'name' ? 'PiPencil' : 'PiTag'}
    tone="teal"
    width={440}
    fullscreenOnMobile={false}
    preventClose={pending}
    {close}
>
    <form
        onsubmit={(event) => {
            event.preventDefault()
            if (!pending && !disabled) submit()
        }}
    >
        {@render children()}
        <div class="button-row">
            <Button color="gray" variant="light" onclick={dismiss} disabled={pending}>
                {t('common.action.cancel')}
            </Button>
            <Button type="submit" color="teal" variant="light" {pending} {disabled}>
                {mode === 'create' ? t('common.action.create') : t('common.action.save')}
            </Button>
        </div>
    </form>
</Overlay>

<style>
    form {
        display: grid;
        gap: var(--mantine-spacing-md);
    }

    .button-row {
        justify-content: flex-end;
        gap: var(--mantine-spacing-md);
    }
</style>
