<script lang="ts">
    import Icon from '../ui/Icon.svelte'
    import branchFlake from './snowflakes/38114.svg?raw'
    import crystalFlake from './snowflakes/1755115.svg?raw'

    let { mobile }: { mobile: boolean } = $props()

    const maxFlakeSize = 22
    const shapes = [null, branchFlake, crystalFlake]
    const remainingShapes: (string | null)[] = []
    const flakes = Array.from({ length: 44 }, (_, index) => {
        const duration = 14 + ((index * 5) % 11)
        const detailed = index % 3 === 0
        let shape: string | null = null
        if (detailed) {
            if (!remainingShapes.length) remainingShapes.push(...shapes)
            const pick = Math.floor(Math.random() * remainingShapes.length)
            shape = remainingShapes.splice(pick, 1)[0] ?? null
        }
        return {
            direction: index % 2 === 0 ? 1 : -1,
            driftScale: 0.55 + ((index * 7) % 9) * 0.1,
            detailed,
            shape,
            offset: 2 + ((index * 37) % 96),
            duration,
            // Start at different heights so flakes are already falling when enabled.
            delay: (-duration * ((index * 17) % 47)) / 47,
            size: detailed ? maxFlakeSize - 2 * (index % 4) : 2 + ((index * 3) % 4),
            opacity: 0.35 + ((index * 3) % 7) * 0.05
        }
    })

    const entry = maxFlakeSize * 1.5

    function fall(node: HTMLElement, flake: (typeof flakes)[number]) {
        // Resolve the drift once. Variables in animated transforms force repeated style work.
        // lvh keeps the path stable when scrolling collapses the mobile browser chrome.
        const drift = (mobile ? 18 : 32) * flake.direction * flake.driftScale
        const path = Array.from({ length: 17 }, (_, index) => {
            const progress = index / 16
            const x = Math.sin(progress * Math.PI * 2) * drift
            return {
                transform: `translate3d(${x}px, calc(${progress * 100}lvh + ${progress * entry}px), 0)`
            }
        })
        const animation = node.animate(path, {
            duration: flake.duration * 1000,
            delay: flake.delay * 1000,
            iterations: Infinity
        })
        return () => animation.cancel()
    }
</script>

<div class="snowfall" aria-hidden="true">
    {#each flakes.slice(0, mobile ? 24 : flakes.length) as flake (flake)}
        <span
            class="flake"
            class:detailed={flake.detailed}
            style:--offset={`${flake.offset}%`}
            {@attach (node) => fall(node, flake)}
            style:top={`-${entry}px`}
            style:--duration={`${flake.duration}s`}
            style:--delay={`${flake.delay}s`}
            style:--size={`${flake.size}px`}
            style:--opacity={flake.opacity}
        >
            {#if flake.detailed}
                <span class="shape" class:reverse={flake.direction < 0}>
                    {#if flake.shape}
                        {@html flake.shape}
                    {:else}
                        <Icon name="TbSnowflake" size={flake.size} />
                    {/if}
                </span>
            {/if}
        </span>
    {/each}
</div>

<style>
    .snowfall {
        position: fixed;
        z-index: 210;
        inset: 0;
        contain: strict;
        overflow: hidden;
        pointer-events: none;
        color: var(--gw-snowfall, light-dark(#417fa6, #deefff));
    }

    .flake {
        position: absolute;
        left: var(--offset);
        width: var(--size);
        height: var(--size);
        border-radius: 50%;
        background: currentColor;
        opacity: var(--opacity);
    }

    .flake.detailed {
        background: transparent;
    }

    .shape {
        display: block;
        width: 100%;
        height: 100%;
        animation: spin calc(var(--duration) * 0.6) linear var(--delay) infinite;
    }

    .shape :global(svg) {
        display: block;
        width: 100%;
        height: 100%;
    }

    .reverse {
        animation-direction: reverse;
    }

    @keyframes spin {
        from {
            transform: rotate(0turn);
        }
        to {
            transform: rotate(1turn);
        }
    }
</style>
