<script lang="ts">
    import { locale } from '../i18n.svelte'
    import ActionChoice from './ActionChoice.svelte'
    import type { IconName } from './icons'
    import Overlay from './Overlay.svelte'

    let {
        icon,
        tone,
        fullscreenOnMobile = true,
        close,
        choose
    }: {
        icon: IconName
        tone: string
        fullscreenOnMobile?: boolean
        close: () => void
        choose: (immediate: boolean) => void
    } = $props()
    const t = $derived(locale.t)
</script>

<Overlay title={t('apply-to-nodes.title')} {icon} {tone} width={440} {fullscreenOnMobile} {close}>
    <div class="stack">
        <ActionChoice
            icon="TbRocket"
            label={t('apply-to-nodes.apply')}
            description={t('apply-to-nodes.apply-description')}
            onclick={() => choose(true)}
        />
        <ActionChoice
            icon="TbDeviceFloppy"
            label={t('apply-to-nodes.later')}
            description={t('apply-to-nodes.later-description')}
            onclick={() => choose(false)}
        />
    </div>
</Overlay>

<style>
    .stack {
        display: grid;
        gap: var(--mantine-spacing-sm);
    }
</style>
