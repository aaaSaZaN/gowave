<script lang="ts">
    import type { HTMLButtonAttributes } from 'svelte/elements'
    import { type ReorderHandleOptions, reorderHandle } from './entity-order'
    import Icon from './Icon.svelte'
    import type { IconName } from './icons'

    interface Props extends HTMLButtonAttributes {
        icon: IconName
        label: string
        href?: string | undefined
        target?: string | undefined
        rel?: string | undefined
        tone?: string
        size?: number
        iconSize?: number
        subtle?: boolean
        pending?: boolean
        reorder?: ReorderHandleOptions | undefined
    }

    let {
        icon,
        label,
        href,
        target,
        rel,
        tone,
        size = 42,
        iconSize = 24,
        subtle = false,
        pending = false,
        reorder,
        disabled,
        type = 'button',
        class: className,
        ...attrs
    }: Props = $props()

    const ink = $derived(
        tone
            ? `light-dark(var(--mantine-color-${tone}-7), var(--mantine-color-${tone}-4))`
            : 'var(--mantine-color-gray-light-color)'
    )
    const edge = $derived(
        tone ? `var(--mantine-color-${tone}-6)` : 'var(--mantine-color-default-border)'
    )
    const shade = $derived(tone ? `var(--mantine-color-${tone}-7)` : 'var(--mantine-color-dark-6)')
</script>

<svelte:element
    this={href ? 'a' : 'button'}
    {@attach reorderHandle(() => reorder)}
    {...attrs}
    type={href ? undefined : type}
    disabled={href ? undefined : disabled || pending}
    aria-busy={pending || attrs['aria-busy']}
    {href}
    {target}
    {rel}
    class={[
        'mantine-UnstyledButton-root',
        'action-icon',
        className,
        { subtle, tinted: tone !== undefined }
    ]}
    aria-label={label}
    title={label}
    style:--action-size={`${size}px`}
    style:--action-ink={ink}
    style:--action-edge={edge}
    style:--action-shade={shade}
>
    {#if pending}
        <span
            class="loading-spinner"
            aria-hidden="true"
            style:--spinner-size={`${iconSize}px`}
        ></span>
    {:else}
        <Icon name={icon} size={iconSize} />
    {/if}
</svelte:element>

<style>
    .action-icon {
        display: inline-grid;
        width: var(--action-size);
        height: var(--action-size);
        flex: 0 0 auto;
        place-items: center;
        position: relative;
        isolation: isolate;
        padding: 0;
        border: 0;
        border-radius: var(--mantine-radius-md);
        background: transparent;
        color: var(--action-ink);
        cursor: var(--reorder-cursor, pointer);
        vertical-align: middle;
        text-decoration: none;
    }

    .action-icon::before {
        position: absolute;
        z-index: -1;
        inset: 0;
        pointer-events: none;
        content: "";
        border: 1px solid var(--action-custom-border, var(--mantine-color-default-border));
        border-radius: inherit;
        background: var(--action-custom-background, var(--mantine-color-default));
    }

    .action-icon.tinted::before {
        border-color: var(
            --action-custom-border,
            color-mix(in srgb, var(--action-edge) 30%, transparent)
        );
        background: var(
            --action-custom-background,
            linear-gradient(
                135deg,
                color-mix(in srgb, var(--action-edge) 15%, transparent),
                color-mix(in srgb, var(--action-shade) 10%, transparent)
            )
        );
    }

    .action-icon.subtle::before {
        border-color: transparent;
        background: transparent;
    }

    .action-icon:not(:disabled):hover::before {
        background-color: color-mix(in srgb, var(--action-ink) 10%, transparent);
    }

    .action-icon:not(:disabled):active::before {
        background-color: color-mix(in srgb, var(--action-ink) 20%, transparent);
    }

    @media (prefers-reduced-motion: no-preference) {
        .action-icon {
            transition: scale 100ms ease-out;
        }

        .action-icon:not(:disabled):active {
            scale: 0.94;
        }
    }

    .action-icon:disabled {
        cursor: not-allowed;
    }

    .action-icon:disabled:not([aria-busy="true"]) {
        color: var(--mantine-color-disabled-color);
    }

    .action-icon:disabled:not([aria-busy="true"])::before {
        background: var(--mantine-color-disabled);
        border-color: transparent;
    }

    @media (max-width: 48em) {
        .action-icon::before {
            inset: max(0px, calc((var(--action-size) - 28px) / 2));
            border-radius: 7px;
        }

        .action-icon :global(svg) {
            max-inline-size: var(--gw-compact-icon);
            max-block-size: var(--gw-compact-icon);
        }
    }
</style>
