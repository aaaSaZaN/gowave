import { existsSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import {
    GetApiTokenScopesCommand,
    GetApiTokensCommand,
    GetPasskeysCommand,
    GetRemnawaveSettingsCommand
} from '@remnawave/backend-contract'

const panel = '/dashboard/'
const token = 'browser-smoke-token'
const squadUuid = '11111111-1111-4111-8111-111111111111'
const externalUuid = '51515151-5151-4151-8151-515151515151'
const base64Uuid = '52525252-5252-4252-8252-525252525252'
const mihomoUuid = '53535353-5353-4353-8353-535353535353'
const hostUuid = '54545454-5454-4454-8454-545454545454'
const result = (response: unknown) => Response.json({ response })

const templateValidationCases = ['MIHOMO', 'STASH', 'CLASH', 'SINGBOX', 'STASH'].map(
    (type, index) => ({
        type,
        uuid: `53535353-5353-4353-8353-53535353535${index + 4}`,
        syntaxError: index === 4
    })
)

// Runs inside Chromium after the app entry module.
async function verify({
    hasChecker,
    externalUuid,
    mihomoUuid,
    squadUuid,
    hostUuid,
    templateValidationCases
}: {
    hasChecker: boolean
    externalUuid: string
    mihomoUuid: string
    squadUuid: string
    hostUuid: string
    templateValidationCases: { type: string; uuid: string; syntaxError: boolean }[]
}) {
    performance.setResourceTimingBufferSize(1500)
    const browserErrors: string[] = []
    window.addEventListener('error', (event) => {
        browserErrors.push(
            event.error instanceof Error ? (event.error.stack ?? event.message) : event.message
        )
    })
    window.addEventListener('unhandledrejection', (event) => {
        browserErrors.push(
            event.reason instanceof Error
                ? (event.reason.stack ?? event.reason.message)
                : String(event.reason)
        )
    })

    async function until<T>(read: () => T | undefined | null | false, message: string): Promise<T> {
        for (let attempt = 0; attempt < 150; attempt++) {
            const value = read()
            if (value) return value
            await new Promise((resolve) => setTimeout(resolve, 50))
        }
        throw new Error(message)
    }

    function expectDialogExit(dialog: HTMLDialogElement, mode = 'fade') {
        if (matchMedia('(prefers-reduced-motion: reduce)').matches) {
            if (dialog.open) throw new Error('A dialog animated with reduced motion enabled')
            return
        }
        const exiting = dialog.getAnimations().some((animation) => {
            const finalFrame =
                animation.effect instanceof KeyframeEffect
                    ? animation.effect.getKeyframes().at(-1)
                    : undefined
            return mode === 'slide'
                ? String(finalFrame?.['transform'] ?? '').includes('100%')
                : Number(finalFrame?.['opacity']) === 0
        })
        if (!dialog.open || !exiting) throw new Error(`The dialog did not animate its ${mode} exit`)
    }

    async function expectSnowAcrossViewport(snowfall: HTMLElement) {
        const { top, left, right, bottom } = snowfall.getBoundingClientRect()
        const { clientWidth, clientHeight } = document.documentElement
        if (top > 1 || left > 1 || right < clientWidth - 1 || bottom < clientHeight - 1) {
            throw new Error('The snowfall layer does not cover the viewport')
        }

        const detailedFlakes = [...snowfall.querySelectorAll('.flake.detailed > span')]
        await until(
            () => detailedFlakes.every((flake) => flake.querySelector('svg[viewBox]')),
            'Snowflake SVGs did not render'
        )
        const shapes = new Set(
            detailedFlakes.map((flake) => flake.querySelector('svg')?.getAttribute('viewBox'))
        )
        if (shapes.size !== 3) {
            throw new Error('Snowfall did not render all three snowflake shapes')
        }
        if (detailedFlakes.some((flake) => Number.parseFloat(getComputedStyle(flake).width) < 16)) {
            throw new Error('Detailed snowflakes are too small to distinguish')
        }
        if (detailedFlakes.some((flake) => !flake.getAnimations().length)) {
            throw new Error('Detailed snowflakes are not spinning')
        }
        const flakes = [...snowfall.children]
        if (flakes.some((flake) => flake.getAnimations().length !== 1))
            throw new Error('Each flake should follow a single animated path')
        const origin = flakes.map((flake) => flake.getBoundingClientRect().top)
        await until(
            () =>
                flakes.some(
                    (flake, index) =>
                        flake.getBoundingClientRect().top > required(origin[index]) + 1
                ),
            'Snowflakes are stationary'
        )

        const occupiedThirds = new Set(
            [...snowfall.children]
                .map((flake) => flake.getBoundingClientRect())
                .filter((flake) => flake.bottom > 0 && flake.top < clientHeight)
                .map((flake) => Math.floor(((flake.left + flake.width / 2) / clientWidth) * 3))
        )
        if (!occupiedThirds.has(0) || !occupiedThirds.has(1) || !occupiedThirds.has(2)) {
            throw new Error('Snow is not falling across the left, center and right of the viewport')
        }
    }

    function required<T>(
        value: T | null | undefined,
        message = 'Expected fixture value was missing'
    ): T {
        if (value == null) throw new Error(message)
        return value
    }
    const select = <T extends HTMLElement = HTMLElement>(selector: string) =>
        document.querySelector<T>(selector)
    const get = <T extends HTMLElement = HTMLElement>(selector: string) =>
        required(select<T>(selector), `Missing element: ${selector}`)
    const setValue = (field: HTMLInputElement | HTMLTextAreaElement, value: string) => {
        field.value = value
        field.dispatchEvent(new Event('input', { bubbles: true }))
    }
    const findButton = (text: string, parent: ParentNode | null = document) =>
        Array.from(parent?.querySelectorAll('button') ?? []).find(
            (button) =>
                (button.getAttribute('aria-label') ??
                    button.textContent.trim().replace(/\s+/g, ' ')) === text
        )
    const getButton = (text: string, parent: ParentNode | null = document) =>
        required(findButton(text, parent), `Missing button: ${text}`)
    const readStorage = <T>(key: string) =>
        JSON.parse(localStorage.getItem(key) ?? 'null') as { state?: T } | null
    const confirmation = () =>
        until(
            () =>
                [...document.querySelectorAll<HTMLDialogElement>('dialog[open]')].find((dialog) =>
                    findButton('Confirm action', dialog)
                ),
            'The action did not open a shared confirmation'
        )
    const confirmAction = async () => {
        const dialog = await confirmation()
        getButton('Confirm action', dialog).click()
        await until(() => !dialog.isConnected, 'Confirmation did not close')
    }
    const chooseOption = async (label: string, value: string, parent: ParentNode) => {
        const field = parent.querySelector<HTMLElement>(`[role=combobox][aria-label="${label}"]`)
        required(field).click()
        const option = await until(() => {
            const list = document.getElementById(
                required(field).getAttribute('aria-controls') ?? ''
            )
            return (
                list &&
                [...list.querySelectorAll<HTMLElement>('[role=option]')].find(
                    (option) => option.textContent.trim() === value
                )
            )
        }, `The ${label} control did not offer ${value}`)
        option.click()
    }
    const clickVisibleCenter = (element: Element) => {
        const rect = element.getBoundingClientRect()
        document
            .elementFromPoint(rect.left + rect.width / 2, rect.top + rect.height / 2)
            ?.dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true }))
    }

    function dragBetween(
        handle: Element,
        target: Element,
        destination: { x?: number; y?: number } = {}
    ) {
        const grip = handle.getBoundingClientRect()
        const to = target.getBoundingClientRect()
        const x = grip.left + grip.width / 2
        const y = grip.top + grip.height / 2
        const destinationX = destination.x ?? to.left + to.width / 2
        const destinationY = destination.y ?? to.top + to.height / 2
        handle.setPointerCapture = () => {}
        const pointer = (type: string, clientX: number, clientY: number) =>
            handle.dispatchEvent(
                new PointerEvent(type, {
                    bubbles: true,
                    isPrimary: true,
                    pointerId: 7,
                    clientX,
                    clientY
                })
            )
        pointer('pointerdown', x, y)
        pointer('pointermove', destinationX, destinationY)
        return () => pointer('pointerup', destinationX, destinationY)
    }

    async function openPalette(mobile = false) {
        const header = select('.dashboard-header')
        if (mobile) {
            getButton('More actions', header).click()
            const item = await until(
                () => findButton('Color palette', select('.action-menu:popover-open')),
                'The mobile menu did not offer the palette editor'
            )
            item.click()
        } else {
            getButton('Color palette', header).click()
        }
        return until(
            () => select<HTMLDialogElement>('dialog.palette-editor[open]'),
            'The palette editor did not open'
        )
    }

    const rootColor = (name: string) =>
        getComputedStyle(document.documentElement).getPropertyValue(name).trim()

    async function customizePalette() {
        const editor = await openPalette()
        getButton('Midnight', editor).click()
        await until(
            () => getComputedStyle(document.body).backgroundColor === 'rgb(10, 17, 33)',
            'Theme selection did not preview the page background'
        )
        const accent = get<HTMLInputElement>('[name=palette-cyan]')
        const save = getButton('Save', editor)
        getButton('New theme', editor).click()
        const name = await until(
            () => select<HTMLInputElement>('.library form input[required]'),
            'Missing theme name'
        )
        setValue(name, 'Fixture night')
        setValue(get<HTMLInputElement>('.library form input[placeholder="XXX"]'), '@artist')
        const add = await until(() => findButton('Add', editor), 'Missing add theme action')
        await until(() => !add.disabled, 'Valid theme name was rejected')
        add.click()
        await until(
            () => select('.library .entry.active')?.textContent.includes('@artist'),
            'Theme credit not shown'
        )
        const previous = rootColor('--mantine-primary-color-filled')
        setValue(accent, '#123xyz')
        await until(
            () => save.disabled && accent.getAttribute('aria-invalid') === 'true',
            'An invalid HEX value could be saved'
        )
        if (rootColor('--mantine-primary-color-filled') !== previous) {
            throw new Error('An incomplete color reached the panel')
        }
        setValue(accent, 'FaC')
        await until(
            () => !save.disabled && rootColor('--mantine-primary-color-filled') === '#ffaacc',
            'Short HEX did not update the primary accent'
        )
        get('dialog.palette-editor summary').click()
        setValue(get<HTMLInputElement>('[name=palette-card]'), '#334455')
        await until(
            () => getComputedStyle(get('.page-header')).backgroundColor === 'rgb(51, 68, 85)',
            'The panel did not preview the card color'
        )
        getButton('Reset Cards and tables', editor).click()
        await until(
            () => rootColor('--gw-card-bg') === '#101d34',
            'Individual reset did not restore the preset color'
        )
        setValue(get<HTMLInputElement>('[name=palette-header]'), '#232054')
        await until(
            () => getComputedStyle(get('.dashboard-header')).backgroundColor === 'rgb(35, 32, 84)',
            'The header color did not update independently'
        )
        setValue(get<HTMLInputElement>('[name=palette-jsonString]'), '#bbffcc')
        await until(
            () =>
                getComputedStyle(get('.palette-editor .json-report .string')).color ===
                'rgb(187, 255, 204)',
            'The JSON viewer did not preview custom string colors'
        )
        if (localStorage.getItem('gowave-palette')) throw new Error('The preview was persisted')
        save.click()
        await until(() => !editor.isConnected, 'Saving did not close the palette editor')
    }

    async function checkSavedPalette() {
        if (
            rootColor('--mantine-primary-color-filled') !== '#ffaacc' ||
            rootColor('--gw-json-string') !== '#bbffcc' ||
            rootColor('--gw-header-bg') !== '#232054'
        ) {
            throw new Error('The custom palette did not survive reloading')
        }
        const previous = localStorage.getItem('gowave-palette')
        const preview = await openPalette()
        if (!select('.library .entry.active')?.textContent.includes('Fixture night'))
            throw new Error('Reloading lost the selected theme')
        getButton('Export', preview).click()
        const author = await until(
            () => select<HTMLInputElement>('.library form input[placeholder="XXX"]'),
            'Missing export author'
        )
        if (author.value !== '@artist') throw new Error('Export lost the author')
        getButton('Close', select('.library')).click()
        const picker = get<HTMLInputElement>('.library input[type=file]')
        function uploadTheme(data: string) {
            const transfer = new DataTransfer()
            transfer.items.add(new File([data], 'theme.json', { type: 'application/json' }))
            picker.files = transfer.files
            picker.dispatchEvent(new Event('change', { bubbles: true }))
        }
        uploadTheme('{"version":99}')
        await until(() => select('.library [role=alert]'), 'Invalid theme was accepted')
        uploadTheme(
            JSON.stringify({
                version: 1,
                name: 'Fixture night',
                author: '@guest',
                scheme: 'dark',
                preset: 'graphite',
                colors: { cyan: '#33ccdd' }
            })
        )
        await until(
            () =>
                select('.library .entry.active')?.textContent.includes('Fixture night (2)') &&
                rootColor('--mantine-primary-color-filled') === '#33ccdd',
            'Import did not create an independent copy'
        )
        get('.library .entry:not(.active) .pick').click()
        await until(
            () => rootColor('--mantine-primary-color-filled') === '#ffaacc',
            'Selecting a saved theme lost edited colors'
        )
        getButton('Light', preview).click()
        await until(
            () => rootColor('--mantine-primary-color-filled') === '#0c8599',
            'The light scheme inherited custom dark colors'
        )
        getButton('Sakura', preview).click()
        await until(
            () => rootColor('--mantine-primary-color-filled') === '#b93773',
            'The light scheme did not preview a different preset'
        )
        getButton('Cancel', preview).click()
        await until(
            () => !preview.isConnected && rootColor('--mantine-primary-color-filled') === '#ffaacc',
            'Cancelling the preview did not restore the saved scheme'
        )
        if (localStorage.getItem('gowave-palette') !== previous)
            throw new Error('Cancelling the preview changed stored preferences')

        const temporary = await openPalette()
        getButton('Graphite', temporary).click()
        setValue(get<HTMLInputElement>('[name=palette-text]'), '#171719')
        await until(
            () =>
                temporary.querySelector('footer [role=status]') &&
                getComputedStyle(temporary).color !== 'rgb(23, 23, 25)',
            'The palette editor did not protect its controls from an unreadable color combination'
        )
        const setItem = Storage.prototype.setItem
        try {
            Storage.prototype.setItem = function (key, value) {
                if (key === 'gowave-palette') throw new Error('Storage disabled')
                setItem.call(this, key, value)
            }
            getButton('Save', temporary).click()
            const notice = await until(
                () => !temporary.isConnected && select('.notifications:popover-open [role=alert]'),
                'The storage warning disappeared with the palette editor'
            )
            if (
                rootColor('--mantine-color-body') !== '#171719' ||
                localStorage.getItem('gowave-palette') !== previous
            )
                throw new Error('A failed palette write did not preserve the current session')
            getButton('Close', notice).click()
            await until(() => !notice.isConnected, 'The storage warning could not be dismissed')
        } finally {
            Storage.prototype.setItem = setItem
        }
        const reset = await openPalette()
        getButton('Reset', reset).click()
        getButton('Save', reset).click()
        await until(
            () =>
                !reset.isConnected &&
                rootColor('--mantine-primary-color-filled') === '#0c8599' &&
                getComputedStyle(document.body).backgroundColor === 'rgb(22, 27, 34)',
            'Reset left custom palette styles behind'
        )
    }

    try {
        await until(
            () => select('main h1')?.textContent === 'Quick open',
            'Svelte dashboard failed to mount'
        )
        const telegramBanner = () => select('aside[aria-label="Gowave on Telegram"]')
        const telegramChecked = 'fixture-telegram-dismissed'
        if (!sessionStorage.getItem(telegramChecked)) {
            const banner = await until(telegramBanner, 'The Telegram banner did not appear')
            const link = banner.querySelector('a')
            if (link?.href !== 'https://t.me/gowave-preview' || link.target !== '_blank') {
                throw new Error('The Telegram banner does not link to the configured channel')
            }
            getButton('Don’t show again', banner).click()
            await until(() => !telegramBanner(), 'The Telegram banner did not close')
            await customizePalette()
            sessionStorage.setItem(telegramChecked, '1')
            location.reload()
            return
        }
        if (telegramBanner()) throw new Error('The Telegram banner reappeared after reloading')
        await checkSavedPalette()
        const description = select('.page-description')
        const writeText = navigator.clipboard.writeText
        let copiedText: string | undefined
        navigator.clipboard.writeText = (value) => {
            copiedText = value
            return Promise.resolve()
        }
        try {
            required(description).click()
            const notice = await until(
                () => select('.copy-notice [role=status]'),
                'Copying the page description did not show confirmation'
            )
            if (copiedText !== required(description).textContent.trim()) {
                throw new Error('Copying the page description wrote a different value')
            }
            getButton('Close', notice.parentElement).click()
            await until(() => !select('.copy-notice'), 'The copy confirmation did not close')
        } finally {
            navigator.clipboard.writeText = writeText
        }
        const scope = new URL(document.baseURI).pathname
        window.dispatchEvent(new Event('offline'))
        await until(
            () =>
                select('.connection-overlay [role=status]')?.textContent.includes(
                    'Connection lost'
                ),
            'The connection status did not report going offline'
        )
        await until(() => !select('.connection-overlay'), 'The connection probe did not recover')
        const target = select<HTMLInputElement>('input[name=user]')
        const submit = target?.closest('form')?.querySelector<HTMLButtonElement>('[type=submit]')
        if (!target || !submit?.disabled) throw new Error('Empty entity ID was accepted')
        target.value = '42'
        target.dispatchEvent(new Event('input', { bubbles: true }))
        await until(() => !submit.disabled, 'Quick Open did not react to a valid entity ID')
        submit.click()
        await until(
            () => select('dialog[open] .loading-state[role=status]'),
            'A slow user request did not show loading progress'
        )
        await until(
            () =>
                location.pathname === `${scope}dashboard/open/user/42` &&
                select('dialog[open] h2')?.textContent === 'fixture-42',
            'Quick Open did not display the selected user'
        )
        const previousView = select('.route-content')
        getButton('Close', select<HTMLDialogElement>('dialog[open]')).click()
        await until(
            () => !select<HTMLDialogElement>('dialog[open]'),
            'Quick Open user dialog did not close'
        )
        await until(
            () => select('.navigation-loading [role=status]'),
            'A slow route change did not show navigation progress'
        )
        if (
            previousView?.isConnected &&
            (!previousView.inert || getComputedStyle(previousView).visibility !== 'hidden')
        ) {
            throw new Error('The previous page remained visible while Users was loading')
        }
        await until(
            () => select('.users-panel .table-loading .loading-state[role=status]'),
            'The users panel did not show its initial loading state'
        )

        const userLink = (id: number) =>
            select<HTMLAnchorElement>(`tbody a.username[href$="/open/user/${id}"]`)
        const waitForUserDialog = (id: number) =>
            until(() => {
                const dialog = select<HTMLDialogElement>('dialog[open]')
                return (
                    dialog?.querySelector<HTMLElement>('h2')?.textContent === `fixture-${id}` &&
                    dialog
                )
            }, `The table did not open user ${id}`)
        const firstUserLink = await until(() => userLink(42), 'The first user row did not load')
        const secondUserLink = userLink(43)
        let flashed = false
        const dialogs = new MutationObserver(() => {
            flashed ||= Boolean(select('dialog[open] .loading-state[role=status]'))
        })
        dialogs.observe(document.body, { childList: true, subtree: true })
        required(secondUserLink).click()
        const cachedUserDialog = await waitForUserDialog(43)
        dialogs.disconnect()
        if (flashed) throw new Error('A short user request flashed a loading dialog')
        const strategy = required(
            required(
                cachedUserDialog.querySelector<HTMLInputElement>('input[name=trafficLimitStrategy]')
            ).closest<HTMLElement>('.select-field')
        ).querySelector<HTMLElement>('[role=combobox]')
        required(
            document.getElementById(required(strategy).getAttribute('aria-labelledby') ?? '')
        ).click()
        if (required(strategy).getAttribute('aria-expanded') !== 'false')
            throw new Error('The traffic strategy caption opened the options')
        const backdrop = { bubbles: true, pointerId: 1, clientX: 0, clientY: 0 }
        cachedUserDialog.dispatchEvent(new PointerEvent('pointerdown', backdrop))
        cachedUserDialog.dispatchEvent(new PointerEvent('pointerup', backdrop))
        expectDialogExit(cachedUserDialog)
        cachedUserDialog.dispatchEvent(new PointerEvent('click', backdrop))
        await until(() => !cachedUserDialog.isConnected, 'The user dialog did not close')

        firstUserLink.click()
        const firstUserDialog = await waitForUserDialog(42)
        const subscribeUrl = firstUserDialog.querySelector<HTMLInputElement>(
            'input[id="subscription-url-42"]'
        )
        const urlStyle = getComputedStyle(required(subscribeUrl))
        if (urlStyle.borderTopWidth !== '1px' || urlStyle.borderTopStyle !== 'solid')
            throw new Error('The subscription URL is missing its input border')
        const amount = firstUserDialog.querySelector<HTMLInputElement>('input[name="trafficLimit"]')
        const unit = firstUserDialog.querySelector<HTMLElement>(
            '[role=combobox][aria-label="Traffic unit"]'
        )
        const expiration = firstUserDialog.querySelector<HTMLButtonElement>(
            'button[id$="-expiration"]'
        )
        const amountRect = required(amount).getBoundingClientRect()
        const unitRect = required(unit).getBoundingClientRect()
        if (
            Math.abs(amountRect.height - unitRect.height) > 1 ||
            Math.abs(amountRect.top - unitRect.top) > 1 ||
            getComputedStyle(required(expiration)).fontSize !==
                getComputedStyle(required(amount)).fontSize
        ) {
            throw new Error('User form fields do not share the same control size and alignment')
        }
        const hwidLabel = firstUserDialog.querySelector<HTMLElement>('.hwid-checkbox')
        const hwidCheckbox =
            required(hwidLabel).querySelector<HTMLInputElement>('input[type=checkbox]')
        const hwidLimit = firstUserDialog.querySelector<HTMLInputElement>(
            'input[name=hwidDeviceLimit]'
        )
        required(hwidLabel).click()
        await until(
            () => required(hwidCheckbox).checked && required(hwidLimit).disabled,
            'The HWID checkbox did not disable the numerical limit'
        )
        const { width: hwidWidth, height: hwidHeight } =
            required(hwidCheckbox).getBoundingClientRect()
        if (Math.abs(hwidWidth - hwidHeight) > 1 || hwidWidth > 24 || hwidWidth < 16)
            throw new Error(`The HWID checkbox grew to ${hwidWidth} × ${hwidHeight}`)
        required(hwidLabel).click()
        await until(
            () => !required(hwidCheckbox).checked && !required(hwidLimit).disabled,
            'The HWID limit did not become editable again'
        )

        getButton('HWID devices', firstUserDialog).click()
        const hwidDialog = await until(
            () => select<HTMLDialogElement>('dialog.hwid-modal[open]'),
            'The HWID devices dialog did not open'
        )
        await until(
            () => hwidDialog.querySelector('.platform-cell svg'),
            'The HWID platform icon did not render'
        )
        const hwidScroll = required(hwidDialog.querySelector<HTMLElement>('.table-scroll'))
        if (hwidScroll.getBoundingClientRect().height > 200)
            throw new Error(
                `Single-device HWID table kept empty height ${hwidScroll.getBoundingClientRect().height}`
            )
        const deviceColumns = () => [...hwidDialog.querySelectorAll('th[data-reorder-key]')]
        const originalColumns = deviceColumns()
        dragBetween(
            getButton('Reorder Platform', originalColumns[0]),
            required(originalColumns[2]),
            {
                x: required(originalColumns[2]).getBoundingClientRect().left + 5
            }
        )()
        await until(
            () =>
                deviceColumns()
                    .slice(0, 3)
                    .every(
                        (column, index) =>
                            column ===
                            [originalColumns[1], originalColumns[2], originalColumns[0]][index]
                    ),
            'The first HWID column did not move across the second'
        )
        getButton('Close', hwidDialog).click()
        await until(() => !hwidDialog.isConnected, 'The HWID devices dialog did not close')

        getButton('Request history', firstUserDialog).click()
        const srhDialog = await until(
            () => select<HTMLDialogElement>('dialog.srh-modal[open]'),
            'The subscription request history dialog did not open'
        )
        const responseTypeButton = await until(
            () =>
                [...srhDialog.querySelectorAll<HTMLButtonElement>('button.cell-copy')].find(
                    (button) => button.textContent.trim() === 'XRAY_JSON'
                ),
            'The subscription request history record did not render'
        )
        if (responseTypeButton.getBoundingClientRect().height > 32)
            throw new Error('The subscription response type wrapped across lines')
        getButton('Close', srhDialog).click()
        await until(() => !srhDialog.isConnected, 'The request history dialog did not close')

        getButton('More actions', firstUserDialog).click()
        const moreActionsMenu = await until(
            () => firstUserDialog.querySelector<HTMLElement>('.action-menu:popover-open'),
            'The user actions menu did not open'
        )
        if (findButton('Metadata', moreActionsMenu))
            throw new Error('User actions menu still includes duplicate Metadata item')
        if (moreActionsMenu.querySelectorAll('[role="menuitem"] svg').length !== 4)
            throw new Error('User actions menu items are missing icons')
        getButton('Revoke', moreActionsMenu).click()
        const revokeDialog = await until(
            () => select<HTMLDialogElement>('dialog.revoke-modal[open]'),
            'The revoke modal did not open'
        )
        getButton('Close', revokeDialog).click()
        await until(() => !revokeDialog.isConnected, 'The revoke modal did not close')

        const squadChoice = await until(
            () => firstUserDialog.querySelector<HTMLInputElement>('.squad input[type=checkbox]'),
            'The internal squad choice did not load'
        )
        const wasSelected = squadChoice.checked
        required(squadChoice.closest('label')).click()
        await until(
            () => squadChoice.checked !== wasSelected,
            'The internal squad choice did not respond to its label'
        )
        required(squadChoice.closest('label')).click()
        await until(
            () => squadChoice.checked === wasSelected,
            'The internal squad choice could not be restored'
        )
        firstUserDialog.scrollTop = firstUserDialog.scrollHeight
        if (firstUserDialog.scrollTop === 0) throw new Error('The user dialog did not scroll')
        required(secondUserLink).click()
        const secondUserDialog = await waitForUserDialog(43)
        if (secondUserDialog.scrollTop !== 0)
            throw new Error('The next user dialog inherited the previous scroll position')

        getButton('Close', secondUserDialog).click()
        firstUserLink.click()
        const reopenedUserDialog = await waitForUserDialog(42)
        await new Promise(requestAnimationFrame)
        if (!reopenedUserDialog.isConnected || !reopenedUserDialog.open)
            throw new Error('Closing the previous user dismissed the next dialog')
        getButton('Close', reopenedUserDialog).click()
        await until(() => !reopenedUserDialog.isConnected, 'The reopened user dialog did not close')

        required(secondUserLink).click()
        const unrelatedEdit = await waitForUserDialog(43)
        setValue(
            required(unrelatedEdit.querySelector<HTMLInputElement>('[name=email]')),
            'edited@example.test'
        )
        getButton('Save', unrelatedEdit).click()
        await until(() => !unrelatedEdit.isConnected, 'The unrelated user edit did not save')

        required(userLink(43)).click()
        const clearEdit = await waitForUserDialog(43)
        setValue(required(clearEdit.querySelector<HTMLInputElement>('[name=trafficLimit]')), '0')
        setValue(required(clearEdit.querySelector<HTMLTextAreaElement>('[name=description]')), '')
        const savedTag = clearEdit.querySelector<HTMLInputElement>('[name=tag]')
        getButton('Clear', required(savedTag).closest<HTMLElement>('.select-field')).click()
        await until(
            () => required(savedTag).value === '',
            'Clearing the tag did not update the form'
        )
        getButton('Save', clearEdit).click()
        await until(() => !clearEdit.isConnected, 'The user field clears did not save')

        getButton('Create', select('.users-panel .table-title')).click()
        const createUserDialog = await until(
            () =>
                select<HTMLDialogElement>('dialog[open]')?.querySelector(
                    'input[name=username]:not([type=hidden])'
                )
                    ? select<HTMLDialogElement>('dialog[open]')
                    : null,
            'Create user dialog did not open'
        )
        const createUsername = required(
            createUserDialog.querySelector<HTMLInputElement>('input[name=username]')
        )
        setValue(createUsername, 'bad name!')
        getButton('Create', createUserDialog).click()
        const createErrorToast = await until(
            () => select<HTMLElement>('.mantine-Notification-root[role=alert]'),
            'Invalid user creation did not show a notification toast'
        )
        const toastText =
            createErrorToast.querySelector<HTMLElement>('.mantine-Notification-description')
                ?.textContent ?? ''
        if (!toastText.includes('Username can only contain'))
            throw new Error(`Unexpected create-user toast text: ${toastText}`)
        // The toast slides in from outside the viewport. Wait until it can be hit-tested.
        const toastBox = await until(() => {
            const box = createErrorToast.getBoundingClientRect()
            return box.width > 0 && box.right <= innerWidth && box
        }, 'Create-user notification did not enter the viewport')
        const hitTarget = document.elementFromPoint(
            toastBox.left + toastBox.width / 2,
            toastBox.top + toastBox.height / 2
        )
        if (!hitTarget || !createErrorToast.contains(hitTarget))
            throw new Error('Create-user notification toast was covered by the modal dialog')
        if (createUsername.getAttribute('aria-invalid') !== 'true')
            throw new Error('Invalid username field was not marked aria-invalid')
        if (createUserDialog.querySelector('p.error[role=alert]'))
            throw new Error('User form still rendered an inline bottom error paragraph')
        getButton('Close', createErrorToast).click()
        await until(
            () => !createErrorToast.isConnected,
            'Create-user notification toast did not close'
        )
        getButton('Close', createUserDialog).click()
        await until(() => !createUserDialog.isConnected, 'Create user dialog did not close')

        const header = select('header.dashboard-header')
        const logo = required(header).querySelector<HTMLImageElement>('.brand img')
        await required(logo).decode()
        if (!required(logo).getAttribute('src')?.startsWith(`${scope}favicons/gowave.svg?`)) {
            throw new Error('Dashboard artwork did not preserve the panel base')
        }
        const github = required(header).querySelector<HTMLAnchorElement>(
            'a[href="https://github.com/gowave-labs/gowave"]'
        )
        const telegram = github?.nextElementSibling
        const snowfallButton = getButton('Snowfall', header)
        const recapButton = getButton('Recap', header)
        if (
            telegram?.getAttribute('aria-label') !== 'Telegram' ||
            telegram.getAttribute('target') !== '_blank' ||
            telegram.getAttribute('rel') !== 'noopener noreferrer' ||
            telegram.nextElementSibling !== snowfallButton ||
            snowfallButton.nextElementSibling !== recapButton ||
            !recapButton.nextElementSibling?.getAttribute('aria-label')?.includes('theme')
        ) {
            throw new Error('Dashboard links and controls are out of order')
        }

        const reducedSnowMotion = matchMedia('(prefers-reduced-motion: reduce)').matches
        const month = new Date().getMonth()
        const winter = month === 11 || month < 2
        if (snowfallButton.getAttribute('aria-pressed') !== String(winter)) {
            throw new Error('Snowfall did not use the seasonal default')
        }
        if (!winter) snowfallButton.click()
        let desktopFlakeCount = 0
        if (reducedSnowMotion) {
            await until(
                () => snowfallButton.getAttribute('aria-pressed') === 'true',
                'Snowfall preference could not be enabled with reduced motion'
            )
            if (select('.snowfall')) throw new Error('Snowfall ignored reduced motion')
        } else {
            const snowfall = await until(
                () => select('.snowfall'),
                'Desktop snowfall did not appear'
            )
            desktopFlakeCount = snowfall.childElementCount
            if (
                getComputedStyle(snowfall).pointerEvents !== 'none' ||
                snowfall.getAttribute('aria-hidden') !== 'true' ||
                !snowfall.getAnimations({ subtree: true }).length
            ) {
                throw new Error('Desktop snowfall is not an animated, decorative layer')
            }
            await expectSnowAcrossViewport(snowfall)
        }
        snowfallButton.click()
        await until(
            () => snowfallButton.getAttribute('aria-pressed') === 'false' && !select('.snowfall'),
            'The desktop control did not turn off snowfall'
        )
        if (localStorage.getItem('gowave-snowfall') !== 'false') {
            throw new Error('The desktop control did not save the snowfall preference')
        }

        const language = findButton('Language', header)
        required(language).click()
        const languageMenu = await until(
            () => select('[role=menu][aria-label=Language]'),
            'Language menu did not open'
        )
        if (document.activeElement !== languageMenu)
            throw new Error('Language menu did not take focus')
        languageMenu.dispatchEvent(
            new KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true, cancelable: true })
        )
        if (!document.activeElement?.textContent.includes('English'))
            throw new Error('ArrowDown did not focus the first language choice')
        document.activeElement.dispatchEvent(
            new KeyboardEvent('keydown', { key: 'Escape', bubbles: true })
        )
        await until(
            () => !languageMenu.isConnected && document.activeElement === language,
            'Escape did not dismiss the language menu and restore focus'
        )

        const buildButton = await until(() => {
            const button = findButton('Build info', header)
            return button && !button.disabled && button
        }, 'Build metadata did not load')
        buildButton.click()
        const build = await until(
            () => select<HTMLDialogElement>('dialog.build-info[open]'),
            'Build Info did not open'
        )
        const command = await until(
            () => build.querySelector<HTMLElement>('.command code'),
            'Missing update command'
        )
        const [stableChannel, devChannel] =
            build.querySelectorAll<HTMLInputElement>('input[type=radio]')
        const bounds = build.getBoundingClientRect()
        const controls = [
            devChannel,
            findButton('Copy command', build),
            findButton('Copy build info', build),
            build.querySelector<HTMLAnchorElement>('a.github')
        ]
        if (
            build.scrollWidth > build.clientWidth ||
            command.scrollWidth <= command.clientWidth ||
            controls.some((element) => {
                const box = element?.getBoundingClientRect()
                return !box || box.left < bounds.left || box.right > bounds.right
            })
        ) {
            throw new Error('A long update command overflowed the Build Info dialog')
        }
        required(devChannel).click()
        await until(
            () =>
                build.querySelector<HTMLElement>('[role=status]')?.textContent ===
                'Checking for updates…',
            'Dev check did not enter its loading state'
        )
        required(stableChannel).click()
        await until(
            () =>
                required(stableChannel).checked &&
                build.querySelector<HTMLElement>('.command code'),
            'Could not return to Stable while checking Dev'
        )
        required(devChannel).click()
        await until(() => findButton('Switch', build), 'Dev channel did not show the switch action')
        getButton('Close', build).click()
        await until(
            () => !select<HTMLDialogElement>('dialog.build-info'),
            'Build Info did not close'
        )
        getButton('Recap', header).click()
        const recap = await until(
            () => select<HTMLDialogElement>('dialog.recap[open]'),
            'Recap dialog did not open'
        )
        const total = await until(
            () =>
                select('.recap-card [data-metric=totalUsers]')?.textContent === '14' &&
                select('.recap-card [data-metric=totalUsers]'),
            'Recap did not decode the response'
        )
        getButton('Grid', recap).click()
        await until(() => select('.recap-card[data-style=grid]'), 'Recap background did not change')
        const swatch = findButton('#a78bfa', recap)
        required(swatch).click()
        await until(
            () =>
                required(swatch).getAttribute('aria-pressed') === 'true' &&
                get('.recap-card').style.getPropertyValue('--accent') === '#a78bfa',
            'Accent picker did not update the export card'
        )
        const note = recap.querySelector<HTMLInputElement>('input[name=recap-note]')
        required(note).value = 'Browser test'
        required(note).dispatchEvent(new Event('input', { bubbles: true }))
        await until(
            () => select('.recap-card .customNote')?.textContent === 'Browser test',
            'Custom note did not reach the export card'
        )
        getButton('Users', recap).click()
        await until(() => total.textContent === '🙈', 'Masked Recap value remained visible')
        getButton('Close', recap).click()
        await until(() => !select<HTMLDialogElement>('dialog.recap'), 'Recap did not close')

        const theme = required(header).querySelector<HTMLElement>(
            '[aria-label="Switch to light theme"]'
        )
        required(theme).click()
        await until(
            () => localStorage.getItem('mantine-color-scheme-value') === 'light',
            'Theme preference was not saved'
        )
        const userMenu = select<HTMLAnchorElement>(
            'nav a[href$="/management/users"][aria-haspopup="menu"]'
        )
        required(required(userMenu).parentElement).dispatchEvent(new PointerEvent('pointerenter'))
        const squadLink = await until(
            () =>
                select<HTMLAnchorElement>(
                    'nav [role=menu]:not([inert]) a[href$="/management/internal-squads"]'
                ),
            'The Users menu did not expose its squad links'
        )
        await until(() => {
            const menu = squadLink.closest<HTMLElement>('[role=menu]')
            const menuBox = required(menu).getBoundingClientRect()
            const triggerBox = required(userMenu).getBoundingClientRect()
            const gapTarget = document.elementFromPoint(menuBox.left + 16, triggerBox.bottom + 4)
            return (
                Math.abs(menuBox.top - triggerBox.bottom - 8) < 0.02 &&
                gapTarget?.closest<HTMLElement>('[role=menu]') === menu
            )
        }, 'The desktop menu gap did not preserve pointer access')
        squadLink.click()
        if (!matchMedia('(prefers-reduced-motion: reduce)').matches) {
            await until(
                () =>
                    location.pathname.endsWith('/management/internal-squads') &&
                    get('.route-content')
                        .getAnimations()
                        .some(
                            (animation) =>
                                animation.id === 'dashboard-page-entry' &&
                                required(animation.effect).getTiming().duration === 300
                        ),
                'Changing dashboard pages did not play the entry fade'
            )
        }
        const squadActions = await until(() => findButton('Squad actions'), 'Squads did not load')
        squadActions.click()
        const availableNodes = await until(
            () => findButton('Available nodes'),
            'Squad actions did not load'
        )
        availableNodes.click()
        const nodes = await until(
            () =>
                select('dialog[open] details summary')?.textContent.includes('Demo node') &&
                select<HTMLDialogElement>('dialog[open]'),
            'Squad accessible nodes did not load'
        )
        required(nodes.querySelector('summary')).click()
        if (
            !nodes
                .querySelector<HTMLElement>('details[open] ul')
                ?.textContent.includes('Demo inbound')
        ) {
            throw new Error('Squad node did not expose its active inbound')
        }
        getButton('Close', nodes).click()
        await until(() => !select<HTMLDialogElement>('dialog'), 'Accessible nodes did not close')

        getButton('Squad actions').click()
        await until(() => findButton('Usage stats'), 'Squad actions did not reopen').then(
            (button) => button.click()
        )
        const usage = await until(
            () =>
                select<HTMLDialogElement>('dialog[open]')?.textContent.includes(
                    'No data available'
                ) && select<HTMLDialogElement>('dialog[open]'),
            'Squad usage did not apply its default threshold'
        )
        const threshold = usage.querySelector<HTMLInputElement>('input[name=minTrafficGib]')
        required(threshold).value = '1.5'
        required(threshold).dispatchEvent(new Event('input', { bubbles: true }))
        getButton('Update', usage).click()
        await until(
            () =>
                usage.querySelector<HTMLAnchorElement>(`a[href="${scope}dashboard/open/user/42"]`),
            'Squad usage did not apply the threshold or preserve the user link base path'
        )
        const more = await until(() => {
            const button = findButton('Load more', usage)
            return button && !button.disabled && button
        }, 'Squad usage did not enable pagination')
        more.click()
        await until(
            () =>
                usage.querySelector<HTMLAnchorElement>(
                    `a[href="${scope}dashboard/open/user/43"]`
                ) && !findButton('Load more', usage),
            'Squad usage did not apply the response cursor'
        )
        getButton('Close', usage).click()
        await until(() => !select<HTMLDialogElement>('dialog'), 'Squad usage did not close')

        getButton('Squad actions').click()
        const remove = await until(() => findButton('Remove users'), 'Squad actions did not reopen')
        remove.click()
        const cancel = await confirmation()
        if (document.activeElement !== findButton('Cancel', cancel))
            throw new Error('A confirmation did not focus Cancel')
        getButton('Cancel', cancel).click()
        await until(() => !cancel.isConnected, 'Cancel did not close confirmation')
        if (select('.squad-list li [title=Users] data')?.textContent.trim() === '0')
            throw new Error('Cancel removed squad members')
        getButton('Squad actions').click()
        const removeAfterCancel = await until(
            () => findButton('Remove users'),
            'Squad actions did not reopen after cancellation'
        )
        removeAfterCancel.click()
        await confirmAction()
        await until(
            () => select('.squad-list li [title=Users] data')?.textContent.trim() === '0',
            'Removing members did not refresh the squad'
        )
        getButton('Squad actions').click()
        const add = await until(() => {
            const button = findButton('Add all users')
            return button && !button.disabled && button
        }, 'Squad membership mutation did not settle')
        add.click()
        await confirmAction()
        await until(
            () => select('.squad-list li [title=Users] data')?.textContent.trim() === '2',
            'Adding members did not refresh the squad'
        )

        clickVisibleCenter(get('.squad-list .card-icon'))
        const squadInbounds = await until(
            () =>
                select<HTMLInputElement>('dialog.squad-inbounds[open] input[type=search]')?.closest(
                    'dialog'
                ),
            'Opening the squad did not show the searchable inbound drawer'
        )
        const inboundSearch = squadInbounds.querySelector<HTMLInputElement>('input[type=search]')
        required(inboundSearch).value = 'Second profile'
        required(inboundSearch).dispatchEvent(new Event('input', { bubbles: true }))
        const profileToggle = await until(
            () =>
                squadInbounds.querySelectorAll<HTMLElement>('.profile-toggle').length === 1 &&
                findButton('Second profile', squadInbounds),
            'Searching the squad did not match the profile name'
        )
        profileToggle.click()
        await until(
            () => squadInbounds.querySelector<HTMLInputElement>('.profile-inbounds input:checked'),
            'The grouped drawer did not show the saved inbound'
        )
        required(inboundSearch).value = ''
        required(inboundSearch).dispatchEvent(new Event('input', { bubbles: true }))
        getButton('Flat list', squadInbounds).click()
        const unselected = await until(
            () => squadInbounds.querySelector<HTMLInputElement>('input[value=unselected]'),
            'The flat inbound list did not have its selection filters'
        )
        unselected.click()
        const secondInbound = await until(
            () =>
                squadInbounds
                    .querySelector<HTMLLabelElement>('.flat-list label')
                    ?.textContent.includes('extra-inbound') &&
                squadInbounds.querySelector<HTMLInputElement>('.flat-list input[type=checkbox]'),
            'The Unselected filter did not show the other inbound'
        )
        secondInbound.click()
        await until(
            () => squadInbounds.textContent.includes('No inbounds found'),
            'Selecting the inbound did not update the filtered list'
        )
        required(squadInbounds.querySelector<HTMLInputElement>('input[value=selected]')).click()
        await until(
            () =>
                squadInbounds.querySelectorAll<HTMLInputElement>(
                    '.flat-list input[type=checkbox]:checked'
                ).length === 2,
            'The Selected filter did not retain both drafts'
        )
        required(
            squadInbounds.querySelector<HTMLButtonElement>('.flat-list .inbound-actions button')
        ).click()
        const inboundPreview = await until(
            () => select('dialog[open] .json-report')?.closest('dialog'),
            'The inbound metadata did not open a JSON preview'
        )
        getButton('Close', inboundPreview).click()
        await until(() => !inboundPreview.isConnected, 'The inbound JSON preview did not close')
        getButton('Save', squadInbounds).click()
        await until(
            () =>
                !squadInbounds.isConnected &&
                select('.squad-list li [title=Inbounds] data')?.textContent.trim() === '2',
            'Saving selected inbounds did not refresh the squad card'
        )

        const squadCard = select('.squad-list li')
        if (!findButton('Tags', squadCard)) getButton('Squad actions', squadCard).click()
        const tagsAction = await until(
            () => findButton('Tags', squadCard),
            'The squad menu did not include tag editing'
        )
        tagsAction.click()
        const editor = await until(
            () => select<HTMLDialogElement>('dialog[open]'),
            'Squad editor did not open'
        )
        const tags = editor.querySelector<HTMLInputElement>('input[name=tags]')
        required(tags).value = ' demo, DEMO '
        required(tags).dispatchEvent(new Event('input', { bubbles: true }))
        const saveTags = await until(() => {
            const button = findButton('Save · Tags', editor)
            return button && !button.disabled && button
        }, 'Tag editing did not enable Save')
        saveTags.click()
        await until(
            () =>
                select('.squad-list li')?.textContent.includes('DEMO') &&
                required(tags).value === 'DEMO',
            'Tag changes did not normalize and refresh the squad'
        )
        getButton('Cancel', editor).click()
        await until(() => !select<HTMLDialogElement>('dialog'), 'Squad editor did not close')

        const demoTag = await until(
            () =>
                [...document.querySelectorAll<HTMLButtonElement>('.tag-bar button')].find(
                    (button) => button.textContent.includes('DEMO')
                ),
            'The saved squad tag did not appear in the filter bar'
        )
        demoTag.click()
        await until(
            () => demoTag.getAttribute('aria-pressed') === 'true' && select('.squad-list li'),
            'Tag filter did not retain the matching squad'
        )

        get<HTMLAnchorElement>('nav a[href$="/management/external-squads"]').click()
        const externalCard = await until(
            () =>
                select<HTMLAnchorElement>(`.squad-list a[href$="/external-squad/${externalUuid}"]`),
            'External squad did not load'
        )
        const squadsView = externalCard.closest<HTMLElement>('.route-content')
        await until(
            () =>
                !required(squadsView)
                    .getAnimations()
                    .some((animation) => animation.id === 'dashboard-page-entry'),
            'The squads list entry animation did not finish'
        )
        externalCard.click()
        const external = await until(
            () =>
                select<HTMLInputElement>(
                    'dialog.external-squad-drawer[open] input[name=MIHOMO]'
                )?.closest('dialog'),
            'External squad template selectors did not load'
        )
        if (
            !externalCard.isConnected ||
            required(externalCard.closest<HTMLElement>('.route-content')).inert ||
            required(squadsView)
                .getAnimations()
                .some((animation) => animation.id === 'dashboard-page-entry')
        ) {
            throw new Error('Opening the squad drawer did not preserve the squads list')
        }
        const templateTypes = [
            ...external.querySelectorAll<HTMLInputElement>('input[type=hidden]')
        ].map((field) => field.name)
        const templateInput = (type: string) =>
            required(
                required(external.querySelector<HTMLInputElement>(`input[name=${type}]`))
                    .parentElement
            ).querySelector<HTMLInputElement>('[role=combobox]')
        if (
            document.activeElement !== external ||
            templateTypes.join(',') !== 'XRAY_JSON,MIHOMO,STASH,SINGBOX,CLASH' ||
            !required(templateInput('XRAY_JSON')).disabled
        ) {
            throw new Error(
                'External squad initial focus or template controls differ from the drawer'
            )
        }
        required(templateInput('MIHOMO')).click()
        const mihomoOption = await until(
            () => select('dialog.external-squad-drawer [role=option]'),
            'Mihomo template dropdown did not open'
        )
        mihomoOption.click()
        await until(
            () =>
                required(external.querySelector<HTMLInputElement>('input[name=MIHOMO]')).value ===
                mihomoUuid,
            'Mihomo template was not selected'
        )
        getButton('Save', external).click()
        await until(
            () =>
                external
                    .querySelector<HTMLElement>('[role=status]')
                    ?.textContent.includes('Operation completed'),
            'Saving the visible template did not preserve the hidden Base64 template'
        )
        const templatesTab = await until(() => {
            const tab = findButton('Templates', external)
            return tab && !tab.disabled && tab
        }, 'Saving templates left the tabs disabled')
        templatesTab.focus()
        templatesTab.dispatchEvent(
            new KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true, cancelable: true })
        )
        const addOverride = await until(
            () => external.querySelector<HTMLElement>('[role=combobox][aria-label="Add override"]'),
            'External squad settings did not open by keyboard'
        )
        const settingsTab = findButton('Settings', external)
        if (
            document.activeElement !== settingsTab ||
            settingsTab.getAttribute('aria-selected') !== 'true'
        ) {
            throw new Error('Keyboard navigation did not select and focus the settings tab')
        }
        addOverride.click()
        const randomize = await until(
            () =>
                [...external.querySelectorAll<HTMLElement>('[role=option]')].find(
                    (option) => option.textContent.trim() === 'Randomize hosts'
                ),
            'Randomize hosts was missing from the override list'
        )
        randomize.click()
        const override = await until(
            () =>
                external.querySelector<HTMLInputElement>('input[role=switch][name=randomizeHosts]'),
            'Adding an override did not display its switch'
        )
        override.click()
        getButton('Save', external).click()
        await until(
            () =>
                external
                    .querySelector<HTMLElement>('[role=status]')
                    ?.textContent.includes('Operation completed'),
            'Could not save a selected subscription override'
        )
        getButton('Close', external).click()
        const externalActions = await until(
            () =>
                !external.isConnected &&
                findButton('Squad actions', select('.squad-list li') ?? document),
            'Closing the drawer did not return to the external squads list'
        )
        if (!externalCard.isConnected)
            throw new Error('Closing the squad drawer remounted the squads list')
        externalActions.click()
        const renameExternal = await until(
            () => findButton('Rename', select('.squad-list li') ?? document),
            'The external squad actions did not open'
        )
        renameExternal.click()
        await until(() => {
            const field = select<HTMLInputElement>('dialog[open] input[name=name]')
            return (
                field?.placeholder === 'Fixture external squad' && field === document.activeElement
            )
        }, 'External squad rename action did not open its dialog')
        const identity = get<HTMLDialogElement>('dialog[open]')
        identity.requestClose()
        await until(
            () =>
                !identity.isConnected &&
                document.activeElement === externalActions &&
                !select<HTMLDialogElement>('dialog.external-squad-drawer') &&
                location.pathname.endsWith('/management/external-squads'),
            'Closing the identity form did not restore focus to the squad actions'
        )

        get<HTMLAnchorElement>('nav a[href$="/management/config-profiles"]').click()
        await until(() => select('.profile-list li'), 'Config profiles did not load')
        const browser: Window = window
        const originalFetch = browser.fetch
        try {
            browser.fetch = (input, init) =>
                String(input).endsWith('/PAGE_CONFIG_PROFILES.md')
                    ? Promise.resolve(
                          new Response('[Guide](https://example.org/)\n\n<iframe></iframe>')
                      )
                    : originalFetch(input, init)
            getButton('Help').click()
            const article = await until(
                () => select('dialog[open] article.documentation'),
                'Profile help did not load'
            )
            const guide = required(article.querySelector('a'))
            if (
                article.querySelector('iframe') ||
                guide.target !== '_blank' ||
                !guide.relList.contains('noopener') ||
                !guide.relList.contains('noreferrer')
            )
                throw new Error('Profile help did not sanitize the article and secure its links')
            getButton('Close', article.closest('dialog')).click()
            await until(() => !article.isConnected, 'Profile help did not close')
        } finally {
            browser.fetch = originalFetch
        }
        const checker = () => select('[aria-label="Gowave Checker"]:not(progress)')
        const sourceList = () => select('main [role=tabpanel]')
        const openSource = async (name: string) => {
            const title = await until(
                () => findButton(name, sourceList()),
                `Missing source card for ${name}`
            )
            title.focus({ preventScroll: true })
            clickVisibleCenter(title)
            return until(
                () => select<HTMLDialogElement>('dialog[open]:has(input:not([type=hidden]))'),
                `The ${name} card did not open its editor`
            )
        }
        const checkSource = async (dialog: HTMLDialogElement) => {
            const check = await until(() => {
                const button = findButton('Check and preview', dialog)
                return button && !button.disabled && button
            }, 'Preview never became available')
            check.click()
            return until(
                () => findButton('Apply changes', dialog),
                'Preview did not expose a save action'
            )
        }
        const closeSource = async (dialog: HTMLDialogElement) => {
            getButton('Close', dialog).click()
            await until(() => !dialog.isConnected, 'Source editor did not close')
        }
        const firstCard = get('main [role=tabpanel] li')
        const cardHeight = firstCard.offsetHeight
        const menuLeft = required(findButton('Profile actions', firstCard)).getBoundingClientRect()
            .left
        if (!findButton('Nodes (0)', firstCard))
            throw new Error('The zero node count must still open profile relations')
        get('#profile-tabs-tab-variables').click()
        const variables = await openSource('DE variables')
        if (hasChecker) {
            await until(
                () => checker()?.textContent.includes('Loading Gowave Checker'),
                'Checker download progress did not appear'
            )
            if (
                !getButton('Check and preview', variables).disabled ||
                checker()?.querySelector('time')
            )
                throw new Error('The editor reported a result while the checker was loading')
        }
        await until(
            () =>
                checker()
                    ?.querySelector('[role=alert]')
                    ?.textContent.includes('Validation is unavailable'),
            'The editor did not explain a checker startup failure'
        )
        const saveVariables = await checkSource(variables)
        if (
            !saveVariables.disabled ||
            checker()?.querySelector('time') ||
            !findButton('Restart', checker())
        )
            throw new Error('An unavailable checker allowed silent submission or reported success')
        if (hasChecker) {
            const name = required(variables.querySelector<HTMLInputElement>('input[required]'))
            const original = name.value
            getButton('Restart', checker()).click()
            setValue(name, 'Edited during retry')
            await until(
                () => !checker() && !findButton('Apply changes', variables),
                'A retry exposed a result for a different draft'
            )
            setValue(name, original)
            const retrySave = await until(() => {
                const save = findButton('Apply changes', variables)
                return (
                    save &&
                    !save.disabled &&
                    checker()?.textContent.includes('Xray config is valid.') &&
                    save
                )
            }, 'Retry did not validate the restored preview')
            if (
                !checker()?.querySelector('time') ||
                variables.textContent.includes('Passed Xray validation') ||
                variables.querySelector('[title="Active nodes"] data')?.textContent !== '0' ||
                variables.querySelector('[title=Disabled] data')?.textContent !== '0'
            )
                throw new Error('Single-profile validation lost its timestamp or zero node counts')
            retrySave.click()
            await until(
                () => variables.textContent.includes('Saved in the panel'),
                'Could not save an isolated profile'
            )
            if (variables.querySelector('.application-status'))
                throw new Error('Saving with no nodes claimed to deploy a config')
        }
        await closeSource(variables)
        get('#profile-tabs-tab-profiles').click()
        await until(
            () => findButton('Profile actions', sourceList()),
            'Profile list did not return'
        )
        clickVisibleCenter(get('main [role=tabpanel] li .card-icon'))
        await until(
            () => location.pathname.includes('/management/config-profiles/'),
            'Clicking a profile card outside its title did not open it'
        )
        const saveProfile = async () => {
            const configSave = await until(() => {
                const editorError = select('.editor-paper .code-editor [role=alert]')
                if (editorError) throw new Error(editorError.textContent)
                const actions = select('.editor-actions')
                if (!actions?.querySelector('button')) return undefined
                const save = findButton('Save', actions)
                return save && !save.disabled ? save : findButton('Save anyway', actions)
            }, 'Config editor had no save action')
            configSave.click()
            if (configSave.textContent.trim() === 'Save anyway') {
                const saveAnyway = await until(
                    () => select<HTMLDialogElement>('dialog[open]'),
                    'Saving an unvalidated config did not ask for confirmation'
                )
                getButton('Save', saveAnyway).click()
                await until(() => !saveAnyway.isConnected, 'Save confirmation did not close')
            }
        }
        if (hasChecker) {
            await until(
                () =>
                    document.body.textContent.includes('LoG.logLevel:') &&
                    select('.editor-paper .monaco-editor .squiggly-error'),
                'Gowave Checker did not mark the mixed-case log level in Monaco'
            )
        }
        const editorMenu = await until(
            () => findButton('Actions', select('.editor-actions')),
            'The profile editor menu did not load'
        )
        editorMenu.click()
        const keypair = await until(
            () => findButton('Generate keypair', select('.editor-actions [role=menu]')),
            'The editor tools did not offer key generation'
        )
        keypair.click()
        const firstKeyTab = await until(
            () => findButton('X25519', select('dialog[open] [role=tablist]')),
            'The keypair tabs did not open'
        )
        firstKeyTab.focus()
        firstKeyTab.dispatchEvent(new KeyboardEvent('keydown', { key: 'End', bubbles: true }))
        await until(
            () =>
                document.activeElement?.textContent?.trim() === 'ML-KEM768' &&
                document.activeElement.getAttribute('aria-selected') === 'true',
            'Keyboard navigation did not select and focus the last keypair tab'
        )
        getButton('Close', firstKeyTab.closest('dialog')).click()
        await until(
            () => !firstKeyTab.isConnected && document.activeElement === editorMenu,
            'Closing the keypair dialog did not restore the editor menu trigger'
        )
        await saveProfile()
        const configError = await until(
            () => select('.mantine-Notification-root[role=alert]'),
            'Config save failure did not show a notification'
        )
        if (
            configError.querySelector<HTMLElement>('.mantine-Notification-title')?.textContent !==
                'Update Config Profile' ||
            !configError
                .querySelector<HTMLElement>('.mantine-Notification-description')
                ?.textContent.includes('duplicate inbound tag')
        )
            throw new Error('The profile save notification lost its operation or backend message')
        getButton('Close', configError).click()
        await until(() => !configError.isConnected, 'The profile save notification did not close')

        const statusButton = (label: string) => {
            const summary = select('.application-status .status-summary')
            return summary && findButton(label, summary)
        }
        const statusDetails = () => select('.application-status .status-details:not([hidden])')
        const previousFailures = await until(
            () => statusButton('Failed 25'),
            'The editor did not count all nodes with the same persisted rejection'
        )
        if (statusDetails() || get('.application-status').offsetHeight > 64)
            throw new Error('A large number of failures expanded the status bar')
        previousFailures.click()
        const failures = await until(statusDetails, 'Failed nodes did not expand')
        if (
            failures.querySelectorAll('li').length !== 25 ||
            failures.querySelectorAll('code').length !== 1 ||
            !failures.textContent.includes('Previous config rejected')
        )
            throw new Error('Expanding the failure count did not group nodes by their error')
        previousFailures.click()
        await until(() => !statusDetails(), 'Failed nodes did not collapse')
        const configLine = await until(
            () => select('.editor-paper .monaco-editor .view-line'),
            'The config editor did not render its document'
        )
        const originalConfigLine = configLine.textContent
        const { x: configX, y: configY, height: configHeight } = configLine.getBoundingClientRect()
        document.body.dataset['editorInput'] = JSON.stringify({
            text: ' ',
            x: configX + 4,
            y: configY + configHeight / 2
        })
        await until(
            () =>
                select('.editor-paper .monaco-editor .view-line')?.textContent !==
                originalConfigLine,
            'The config editor did not accept the edit before saving'
        )
        const editorNode = get('.editor-paper .monaco-editor')
        const editedLine = get('.editor-paper .monaco-editor .view-line').textContent
        const matchesEditorColor = (color: string) =>
            ['.monaco-editor-background', '.margin'].every((selector) => {
                const element = editorNode.querySelector(selector)
                return element && getComputedStyle(element).backgroundColor === color
            })
        const editorPalette = await openPalette()
        getButton('Dark', editorPalette).click()
        await until(() => matchesEditorColor('rgb(22, 27, 34)'), 'Dark mode did not reach Monaco')
        getButton('Sakura', editorPalette).click()
        await until(
            () => matchesEditorColor('rgb(34, 24, 32)'),
            'Sakura did not reach Monaco and its gutter'
        )
        setValue(get<HTMLInputElement>('[name=palette-editorBackground]'), '#242333')
        await until(
            () => matchesEditorColor('rgb(36, 35, 51)'),
            'The editor background override was ignored'
        )
        getButton('Cancel', editorPalette).click()
        await until(
            () => !editorPalette.isConnected && matchesEditorColor('rgb(255, 255, 255)'),
            'Cancel did not restore Monaco'
        )
        if (
            !editorNode.isConnected ||
            get('.editor-paper .monaco-editor .view-line').textContent !== editedLine
        )
            throw new Error('Changing theme replaced the editor or lost unsaved input')
        await saveProfile()
        await until(
            () => statusButton('Checking 2'),
            'The editor treated the saved profile as already applied on its online nodes'
        )
        if (statusButton('Failed 25') || statusDetails())
            throw new Error('The editor showed an old rejection as the result of the new save')
        await until(
            () => statusButton('Checking 1') && statusButton('Failed 1'),
            'One node rejecting the config hid another node still applying it'
        )
        const applied = await until(
            () => statusButton('Applied 1'),
            'The editor did not confirm successful application on the node'
        )
        applied.click()
        await until(
            () => statusDetails()?.querySelector('li')?.textContent === 'GeoCheck node',
            'The successful nodes did not expand'
        )
        required(statusButton('Failed 1')).click()
        const failed = await until(
            () =>
                statusDetails()?.querySelector('code')?.textContent ===
                    'Fixture Xray rejected the config' && statusDetails(),
            'The editor did not show the current Xray error on expansion'
        )
        if (
            failed.querySelectorAll('li').length !== 1 ||
            required(failed.querySelector('li')).textContent !== 'Panel core node'
        )
            throw new Error('The editor lost the rejected node or reported a disabled node')

        get<HTMLAnchorElement>('nav a[href$="/management/config-profiles"]').click()
        await until(() => select('.profile-list li'), 'Config profiles did not reopen')
        window.dispatchEvent(new KeyboardEvent('keydown', { key: 'f', ctrlKey: true }))
        const spotlight = await until(
            () => select<HTMLDialogElement>('.entity-spotlight[open]'),
            'Config profile spotlight did not open with Ctrl+F'
        )
        const searchProfiles = spotlight.querySelector('input')
        if (document.activeElement !== searchProfiles)
            throw new Error('Spotlight search did not focus')
        const initialResult = spotlight.querySelector<HTMLElement>('[aria-selected=true]')
        searchProfiles.dispatchEvent(
            new KeyboardEvent('keydown', { key: 'ArrowDown', cancelable: true, bubbles: true })
        )
        await until(() => {
            const result = spotlight.querySelector<HTMLElement>('[aria-selected=true]')
            return result && result !== initialResult
        }, 'ArrowDown did not change the active spotlight result')
        searchProfiles.value = 'first'
        searchProfiles.dispatchEvent(new Event('input', { bubbles: true }))
        await until(
            () =>
                spotlight.querySelectorAll<HTMLElement>('[role=option]').length === 1 &&
                spotlight.querySelector('mark')?.textContent === 'First',
            'Spotlight did not filter and highlight the matching query'
        )
        spotlight.close()
        await until(() => !spotlight.open, 'Spotlight did not close')
        const profileNames = () =>
            [...document.querySelectorAll<HTMLElement>('.profile-list h2')].map((heading) =>
                heading.textContent.trim()
            )
        const profileCards = [...document.querySelectorAll<HTMLElement>('.profile-list li')]
        clickVisibleCenter(getButton('Profile actions', profileCards[0]))
        const profileActions = await until(
            () => select('[role=menu][aria-label="Profile actions"]:popover-open'),
            'Profile actions did not open'
        )
        if (!findButton('Quick view', profileActions) || !findButton('Download', profileActions)) {
            throw new Error('Profile menu is missing Quick view or Download')
        }
        profileActions.hidePopover()
        const profileHandle = findButton('Reorder First profile', profileCards[0])
        const releaseProfile = dragBetween(required(profileHandle), required(profileCards[1]), {
            x: required(profileCards[1]).getBoundingClientRect().left + 8
        })
        await until(
            () =>
                ['--reorder-x', '--reorder-y'].some(
                    (property) =>
                        parseFloat(required(profileCards[1]).style.getPropertyValue(property)) < 0
                ),
            'The next profile did not move out of the way during the drag'
        )
        releaseProfile()
        await until(
            () =>
                profileNames().join(',') === 'Second profile,First profile' &&
                required(profileHandle).hasAttribute('data-reorder-handle'),
            'Config profile reorder did not persist'
        )
        const secondProfile = select('.profile-list li')
        clickVisibleCenter(getButton('Inbounds (1)', secondProfile))
        const inbound = await until(
            () =>
                select('dialog[open] summary')?.textContent.includes('fixture-inbound') &&
                select('dialog[open] summary'),
            'Config profile inbounds did not load'
        )
        inbound.click()
        await until(
            () =>
                select<HTMLAnchorElement>('dialog[open] a[href*="/open/internal-squad/"]')
                    ?.textContent === 'Demo squad',
            'Config profile inbound did not link its squad'
        )
        getButton('Close', select<HTMLDialogElement>('dialog[open]')).click()
        await until(() => !inbound.isConnected, 'Inbound dialog did not close')
        getButton('Nodes (1)', secondProfile).click()
        await until(
            () =>
                select<HTMLAnchorElement>('dialog[open] a[href*="/open/node/"]')?.textContent ===
                'GeoCheck node',
            'Config profile did not link its active node'
        )
        getButton('Close', select<HTMLDialogElement>('dialog[open]')).click()
        await until(() => !select<HTMLDialogElement>('dialog[open]'), 'Node dialog did not close')
        getButton('Profile actions', secondProfile).click()
        await until(
            () => findButton('View computed', secondProfile),
            'Profile actions did not open'
        ).then((button) => button.click())
        await until(
            () => select('dialog[open] pre')?.textContent.includes('fixture-computed'),
            'Computed config did not load'
        )
        getButton('Close', select<HTMLDialogElement>('dialog[open]')).click()
        await until(
            () => !select<HTMLDialogElement>('dialog[open]'),
            'Computed config dialog did not close'
        )
        getButton('Profile actions', secondProfile).click()
        await until(() => findButton('Rename', secondProfile), 'Profile actions did not open').then(
            (button) => button.click()
        )
        const renameDialog = await until(
            () => select<HTMLDialogElement>('dialog[open]'),
            'Rename dialog did not open'
        )
        const name = renameDialog.querySelector<HTMLInputElement>('input[name=name]')
        required(name).value = 'Renamed profile'
        required(name).dispatchEvent(new Event('input', { bubbles: true }))
        getButton('Save', renameDialog).click()
        await until(
            () =>
                !select<HTMLDialogElement>('dialog[open]') &&
                profileNames().join(',') === 'Renamed profile,First profile',
            'Config profile rename did not persist'
        )
        getButton('Profile actions', select('.profile-list li')).click()
        await until(
            () => findButton('Tags', select('.profile-list li')),
            'Profile actions did not open'
        ).then((button) => button.click())
        const profileTags = await until(
            () => select<HTMLDialogElement>('dialog[open]'),
            'Profile tag editor did not open'
        )
        const profileTagInput = profileTags.querySelector<HTMLInputElement>('input[name=tags]')
        required(profileTagInput).value = ' stage, STAGE '
        required(profileTagInput).dispatchEvent(new Event('input', { bubbles: true }))
        getButton('Save', profileTags).click()
        await until(
            () =>
                !select<HTMLDialogElement>('dialog[open]') &&
                select('.profile-list li')?.textContent.includes('STAGE'),
            'Profile tags did not refresh'
        )
        get<HTMLButtonElement>('.tag-bar button:nth-child(2)').click()
        await until(
            () => profileNames().join(',') === 'Renamed profile',
            'Profile tag filter did not select the matching profile'
        )

        getButton('Xray snippets').click()
        const snippets = await until(() => {
            const dialog = select<HTMLDialogElement>('dialog[open]')
            return dialog && findButton('Demo snippet', dialog) && dialog
        }, 'Xray snippets did not load')
        getButton('Demo snippet', snippets).click()
        const snippetEditor = await until(
            () => snippets.querySelector<HTMLElement>('.monaco-editor'),
            'Snippet editor did not load Monaco'
        )
        await until(() => {
            const host = snippets.querySelector<HTMLElement>('.snippet-editor')
            const hostHeight = host?.getBoundingClientRect().height ?? 0
            const editorHeight = snippetEditor.getBoundingClientRect().height
            return (
                hostHeight >= 150 &&
                editorHeight >= hostHeight - 40 &&
                snippets.querySelector<HTMLElement>('.monaco-editor .view-line')
            )
        }, 'Snippet editor did not fill its container')
        getButton('Save', snippets).click()
        const apply = await until(
            () => findButton('Apply now', snippets),
            'Editing a snippet did not offer to apply it to nodes'
        )
        apply.click()
        await until(
            () =>
                !findButton('Apply now', snippets) &&
                snippets.querySelector<HTMLElement>('[role=status]'),
            'Snippet sync did not finish'
        )
        getButton('Actions for Demo snippet', snippets).click()
        const deleteSnippet = await until(
            () => findButton('Delete', snippets.querySelector('[role=menu]')),
            'The snippet actions did not open'
        )
        deleteSnippet.click()
        await confirmAction()
        const applyDeletion = await until(
            () => !findButton('Demo snippet', snippets) && findButton('Apply now', snippets),
            'Deleting a snippet did not refresh the list and offer to apply it to nodes'
        )
        applyDeletion.click()
        await until(
            () =>
                !findButton('Apply now', snippets) &&
                snippets.querySelector<HTMLElement>('[role=status]'),
            'Syncing a deleted snippet did not finish'
        )
        getButton('Close', snippets).click()
        await until(
            () => !select<HTMLDialogElement>('dialog[open]'),
            'Snippet dialog did not close'
        )

        get('#profile-tabs-tab-template').click()
        const baseActions = await until(
            () => findButton('Actions for Base', sourceList()),
            'Template list did not load'
        )
        const baseCard = required(baseActions.closest('li'))
        const emptyCard = required(getButton('Empty', sourceList()).closest('li'))
        if (
            baseCard.offsetHeight !== cardHeight ||
            baseActions.getBoundingClientRect().left !== menuLeft ||
            baseCard.querySelector('[title="Config Profiles"] data')?.textContent !== '1' ||
            baseCard.querySelector('[title=Nodes] data')?.textContent !== '1' ||
            emptyCard.querySelectorAll('data[value="0"]').length !== 2 ||
            emptyCard.querySelector('button data')
        )
            throw new Error(
                'Template geometry, static counters or profile links differ from profiles'
            )
        getButton('Actions for Empty', emptyCard).click()
        const deleteTemplate = await until(
            () => findButton('Delete', emptyCard.querySelector('[role=menu]')),
            'Missing delete action'
        )
        deleteTemplate.click()
        const confirmDelete = await confirmation()
        getButton('Cancel', confirmDelete).click()
        await until(() => !confirmDelete.isConnected, 'Could not cancel template deletion')
        const emptySource = await openSource('Empty')
        await checkSource(emptySource)
        if (checker() || !emptySource.textContent.includes('Only the source syntax was checked'))
            throw new Error('An unlinked template claimed Xray validation')
        getButton('Cancel', emptySource).click()
        await until(
            () =>
                !emptySource.isConnected &&
                document.activeElement === getButton('Empty', sourceList()),
            'Cancel did not return focus to the template title'
        )
        if (hasChecker) {
            const fleet = await openSource('Fleet')
            const applyFleet = await checkSource(fleet)
            const successTime = checker()?.querySelector('time')?.textContent
            if (
                !successTime ||
                !checker()?.textContent.includes('Xray config is valid.') ||
                !fleet.textContent.includes('Checked 3 of 3') ||
                !fleet.textContent.includes('Errors 1') ||
                fleet.querySelector('[title="Active nodes"] data')?.textContent !== '12' ||
                fleet.querySelector('[title=Disabled] data')?.textContent !== '3' ||
                !applyFleet.disabled
            )
                throw new Error(
                    'The review lost a failed profile or counted a target multiple times'
                )
            getButton('Show error in DE-2', fleet).click()
            const invalid = await until(
                () => checker()?.querySelector('[role=alert]'),
                'The error shortcut did not select the failed profile'
            )
            if (
                !invalid.textContent.includes('log.loglevel:') ||
                !invalid.querySelector('time') ||
                !invalid.closest('section[aria-label="DE-2"]')
            )
                throw new Error('The selected profile lost its checker diagnostic')
            fleet.scrollTop = fleet.scrollHeight
            const close = getButton('Close', fleet)
            await until(() => {
                const rect = close.getBoundingClientRect()
                return close.contains(
                    document.elementFromPoint(rect.right - 5, rect.top + rect.height / 2)
                )
            }, 'The diff intercepted a click on the sticky close button')
            getButton('JSON', fleet).click()
            await until(
                () =>
                    !fleet.querySelector('.monaco-diff-editor') &&
                    fleet.querySelector('.output .monaco-editor .view-line'),
                'The JSON preview did not replace the diff'
            )
            if (
                fleet.textContent.includes('fixture-secret') ||
                !fleet.textContent.includes('••••••')
            )
                throw new Error('The JSON preview exposed a private key')
            getButton('Expanded JSON', fleet).click()
            if (!checker()?.textContent.includes('log.loglevel:'))
                throw new Error('Changing output mode lost the diagnostic')
            // Wait for a different wall-clock second so selection time cannot pass for check time.
            await until(
                () => new Date().toTimeString().slice(0, 8) !== successTime,
                'Clock did not advance'
            )
            getButton('DE-1', fleet).click()
            await until(
                () => checker()?.textContent.includes('Xray config is valid.'),
                'Returning to a valid profile did not restore its diagnostic'
            )
            if (
                checker()?.querySelector('time')?.textContent !== successTime ||
                !fleet.textContent.includes('log.loglevel:') ||
                !applyFleet.disabled
            )
                throw new Error('Switching profiles rewrote the check time or hid another failure')
            const field = required(fleet.querySelector<HTMLInputElement>('input[maxlength="64"]'))
            setValue(field, 'Edited')
            await until(
                () => !checker() && !findButton('Apply changes', fleet),
                'Editing the draft left a previous success or apply token visible'
            )
            setValue(field, 'Fleet')
            await until(
                () => !getButton('Close', fleet).disabled,
                'Reverting the name did not clear dirty state'
            )
            await closeSource(fleet)

            const batch = await openSource('Batch')
            let pending = false
            const observer = new MutationObserver(() => {
                const progress = batch.querySelector('progress')
                if (!progress || progress.value >= progress.max) return
                const last = findButton('DE-5', batch)
                pending = Boolean(
                    last?.parentElement?.textContent.includes('Not checked') &&
                        findButton('Apply changes', batch)?.disabled
                )
            })
            observer.observe(batch, { childList: true, subtree: true })
            try {
                await checkSource(batch)
                await until(
                    () => batch.textContent.includes('Checked 5 of 5'),
                    'Batch checks did not finish'
                )
                if (!pending)
                    throw new Error('Unchecked profiles were not marked pending during validation')
            } finally {
                observer.disconnect()
            }
            getButton('DE-2', batch).click()
            const longError = await until(() => {
                const panel = checker()
                return panel?.textContent.includes('INVALID') && panel
            }, 'The long checker message did not load')
            if (
                longError.scrollHeight <= longError.clientHeight ||
                longError.scrollWidth > longError.clientWidth ||
                longError.clientHeight > innerHeight / 4
            )
                throw new Error(
                    'A long checker diagnostic expanded the preview instead of wrapping and scrolling'
                )
            await closeSource(batch)
        }
        baseActions.click()
        const editTemplate = await until(
            () => findButton('Edit', baseCard.querySelector('[role=menu]')),
            'Missing template edit action'
        )
        if (!getButton('Delete', baseCard).disabled)
            throw new Error('A linked template could be deleted')
        editTemplate.click()
        const checkTemplate = await until(() => {
            const button = findButton('Check and preview', select('dialog[open]'))
            return button && !button.disabled ? button : null
        }, 'Template check is unavailable')
        await until(() => {
            const spans = document.querySelectorAll(
                'dialog[open] .monaco-editor .view-line > span > span'
            )
            const colors = new Set(
                Array.from(spans)
                    .filter((span) => /[a-z]/.test(span.textContent))
                    .map((span) => getComputedStyle(span).color)
            )
            return colors.size >= 3
        }, 'Template keys, strings and Go variables lack distinct highlighting')
        checkTemplate.click()
        const review = await until(
            () => select<HTMLDialogElement>('dialog[open]:has(.monaco-diff-editor)'),
            'Diff did not open'
        )
        if (!review.textContent.includes('DE Host') || !getButton('Apply changes', review).disabled)
            throw new Error('Destructive template change was not gated')
        for (const checkbox of review.querySelectorAll<HTMLInputElement>('input[type=checkbox]')) {
            if (!checkbox.closest('label')?.textContent.includes('Show sensitive values'))
                checkbox.click()
        }
        const applyTemplate = await until(() => {
            const button = getButton('Apply changes', review)
            return button.disabled ? null : button
        }, 'Template change was not confirmed')
        applyTemplate.click()
        const rejected = await until(
            () => findButton('Applied 1', review) && findButton('Failed 1', review),
            'Template application status did not load'
        )
        getButton('Applied 1', review).click()
        await until(
            () => review.querySelector('.application-status li')?.textContent === 'DE / first',
            'The grouped deployment did not list its successful node'
        )
        rejected.click()
        await until(
            () =>
                review.textContent.includes('DE / second') &&
                review.textContent.includes('previous config retained'),
            'Template rejection missing'
        )
        getButton('Close', review).click()
        await until(() => !review.isConnected, 'Template dialog did not close')
        get('#profile-tabs-tab-profiles').click()
        await until(() => select('.profile-list li'), 'Profile list did not return')
        getButton('Create', select('main')).click()
        const profileName = await until(
            () => select<HTMLInputElement>('dialog[open] input[name=name]'),
            'The profile creation form did not open'
        )
        if (document.activeElement !== profileName || !profileName.required)
            throw new Error('The profile name was not focused and required')
        if (
            getButton('Create', profileName.closest('dialog')).disabled ||
            profileName.validity.valid
        )
            throw new Error('The empty profile form did not preserve required-field validation')
        profileName.value = 'New profile'
        profileName.dispatchEvent(new Event('input', { bubbles: true }))
        await until(
            () => !getButton('Create', profileName.closest('dialog')).disabled,
            'The profile name was rejected'
        )
        getButton('Create', profileName.closest('dialog')).click()
        await until(
            () =>
                location.pathname.endsWith(
                    '/management/config-profiles/44444444-4444-4444-8444-444444444441'
                ),
            'Creating a profile did not open its editor'
        )

        get<HTMLAnchorElement>('nav a[href$="/management/nodes"]').click()
        await until(
            () => select<HTMLAnchorElement>('main.nodes-page ul a[href*="/open/node/"]'),
            'Node cards did not render before the scroll container could measure them'
        )
        const openRestartOptions = async () => {
            const trigger = await until(() => {
                const button = findButton('Restart all nodes')
                return button && !button.disabled && button
            }, 'The restart-all action did not become available')
            trigger.click()
            return until(
                () => select('dialog[open] .restart-options')?.closest('dialog'),
                'The spiral action did not open the restart options dialog'
            )
        }
        const cancelledRestart = await openRestartOptions()
        getButton('Close', cancelledRestart).click()
        await until(() => !cancelledRestart.isConnected, 'Restart options did not close')
        for (const label of ['Graceful', 'Force']) {
            const dialog = await openRestartOptions()
            const option = [...dialog.querySelectorAll('button')].find(
                (button) => button.querySelector('strong')?.textContent.trim() === label
            )
            if (!option?.querySelector('small')?.textContent.trim())
                throw new Error(`The restart dialog did not explain ${label}`)
            option.click()
            await until(() => !dialog.isConnected, `The ${label} restart did not close the dialog`)
        }
        const restartModes: unknown = await fetch('/fixture/restart-modes').then((response) =>
            response.json()
        )
        if (JSON.stringify(restartModes) !== '[false,true]')
            throw new Error(
                'The restart choices did not send distinct modes or closing sent a request'
            )
        await until(
            () => !getButton('Restart all nodes').disabled,
            'The restart request did not finish refreshing the nodes'
        )
        getButton('Table', select('main')).click()
        await until(
            () => select<HTMLAnchorElement>('main.nodes-page table a[href*="/open/node/"]'),
            'Switching to the node table did not render its rows'
        )
        getButton('Cards', select('main')).click()
        const nodeLink = await until(
            () => select<HTMLAnchorElement>('main.nodes-page ul a[href*="/open/node/"]'),
            'Switching back to cards left the node list empty'
        )
        const nodeCards = [...document.querySelectorAll<HTMLElement>('main.nodes-page .node-item')]
        const vitals = required(nodeCards[0]).querySelector<HTMLElement>('.vitals')
        const ram = required(
            required(vitals).querySelector<HTMLElement>('.memory')
        ).getBoundingClientRect()
        const cpu = required(
            required(vitals).querySelector<HTMLElement>('.la-metric')
        ).getBoundingClientRect()
        if (Math.abs(ram.top + ram.height / 2 - cpu.top - cpu.height / 2) > 2)
            throw new Error('Node metrics wrap to a second line on desktop')
        const firstNodeHandle = findButton('Actions', nodeCards[0])
        const releaseNode = dragBetween(required(firstNodeHandle), required(nodeCards[2]))
        await until(
            () =>
                nodeCards
                    .slice(1)
                    .every((card) => parseFloat(card.style.getPropertyValue('--reorder-y')) < 0),
            'The two intervening nodes did not move out of the way during the drag'
        )
        window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', cancelable: true }))
        releaseNode()
        await until(
            () => !required(nodeCards[1]).hasAttribute('data-reorder-moving'),
            'Cancelling did not restore the node cards'
        )
        if (select('main.nodes-page .node-item') !== nodeCards[0])
            throw new Error('Cancelling changed the saved node order')
        const list = nodeCards[0].parentElement
        const nodeOrder = () => [...required(list).querySelectorAll<HTMLElement>('.node-item')]
        dragBetween(required(firstNodeHandle), required(nodeCards[2]), {
            x: required(list).getBoundingClientRect().left - 8
        })()
        await new Promise(requestAnimationFrame)
        if (nodeOrder()[0] !== nodeCards[0])
            throw new Error('Dropping outside the node list lane changed the order')

        dragBetween(required(firstNodeHandle), required(nodeCards[2]), {
            y: required(list).getBoundingClientRect().bottom + 16
        })()
        await until(
            () =>
                nodeOrder()[0] === nodeCards[1] &&
                nodeOrder()[1] === nodeCards[2] &&
                nodeOrder()[2] === nodeCards[0] &&
                required(firstNodeHandle).hasAttribute('data-reorder-handle'),
            'Dropping past the last node did not persist the three-card order'
        )
        dragBetween(required(firstNodeHandle), required(nodeCards[1]))()
        await until(
            () =>
                nodeOrder().every((card, index) => card === nodeCards[index]) &&
                required(firstNodeHandle).hasAttribute('data-reorder-handle'),
            'The original node order did not return'
        )
        if (select('.notifications')?.textContent.includes('Operation completed'))
            throw new Error('Reordering nodes showed a success notification')
        getButton('Search', select('main')).click()
        const nodeSearch = await until(
            () => select<HTMLDialogElement>('dialog.entity-spotlight[open]'),
            'Nodes did not open the search spotlight'
        )
        const nodeResult =
            findButton('GeoCheck node', nodeSearch) ??
            [...nodeSearch.querySelectorAll<HTMLElement>('[role=option]')].find((item) =>
                item.textContent.includes('GeoCheck node')
            )
        required(nodeResult).click()
        const foundNode = await until(
            () => select<HTMLDialogElement>('dialog.node-details[open]'),
            'Node spotlight did not open the selected node'
        )
        if (!location.pathname.endsWith('/management/nodes'))
            throw new Error('Node spotlight changed the current route')
        const systemCard = await until(
            () => foundNode.querySelector<HTMLElement>('.node-system-card'),
            'The node system card did not render telemetry'
        )
        const meter = systemCard.querySelector<HTMLElement>('[role=progressbar]')
        if (getComputedStyle(required(meter)).height !== '5px')
            throw new Error('The system memory indicator is taller than the reference')
        if (
            required(meter).getAttribute('aria-valuenow') !== '92' ||
            required(meter).querySelector<HTMLElement>(':scope > *')?.style.background !==
                'var(--mantine-color-red-6)'
        ) {
            throw new Error('High memory usage did not show the correct warning')
        }
        if (
            !systemCard.textContent.includes('12.00 Mb/s') ||
            !systemCard.textContent.includes('3.00 TB') ||
            !systemCard.textContent.includes('ens3, docker0, wg0 +1')
        ) {
            throw new Error('System metrics or the network summary are incorrect')
        }
        systemCard.style.width = '300px'
        const hardware = systemCard.querySelector<HTMLElement>('.hardware-stats')
        const cpuRow = required(hardware).firstElementChild
        if (
            required(cpuRow).getBoundingClientRect().width !==
                required(hardware).getBoundingClientRect().width ||
            systemCard.scrollWidth > systemCard.clientWidth
        ) {
            throw new Error(
                'The system card overflowed or truncated the CPU column at narrow widths'
            )
        }
        systemCard.style.removeProperty('width')
        getButton('Close', foundNode).click()
        await until(() => !foundNode.isConnected, 'Node spotlight details did not close')

        getButton('Create', select('main')).click()
        const country = await until(
            () => select<HTMLInputElement>('dialog.node-creation[open] [role=combobox]'),
            'Node creation did not display the country selector'
        )
        country.focus()
        country.value = 'Canada'
        country.dispatchEvent(new Event('input', { bubbles: true }))
        await until(
            () => select('dialog.node-creation [role=option]')?.textContent.includes('Canada'),
            'The country selector did not filter its options'
        )
        country.dispatchEvent(
            new KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true, cancelable: true })
        )
        country.dispatchEvent(
            new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true })
        )
        await until(
            () =>
                select<HTMLInputElement>('dialog.node-creation input[name=countryCode]')?.value ===
                'CA',
            'Enter did not select and serialize the country'
        )
        const wizard = country.closest('dialog')
        setValue(
            required(required(wizard).querySelector<HTMLInputElement>('input[name=name]')),
            'Animation test node'
        )
        setValue(
            required(required(wizard).querySelector<HTMLInputElement>('input[name=address]')),
            '192.0.2.40'
        )
        getButton('Next', wizard).click()
        const selectProfile = await until(
            () => findButton('Select', wizard),
            'The node wizard did not show profile selection'
        )
        selectProfile.click()
        const profilePicker = await until(
            () => select('dialog[open] .profile-heading')?.closest('dialog'),
            'The profile picker did not open'
        )
        await until(() => findButton('Select all', profilePicker), 'No inbound was available').then(
            (button) => button.click()
        )
        getButton('Save', profilePicker).click()
        await until(() => !profilePicker.isConnected, 'The node profile selection did not close')
        getButton('Create node', wizard).click()
        const animateWizard = matchMedia('(prefers-reduced-motion: no-preference)').matches
        for (const [state, asset] of [
            ['connecting', 'satellite'],
            ['error', 'stop-v2'],
            ['connected', 'checkmark']
        ]) {
            await until(() => {
                const panel = required(wizard).querySelector<HTMLElement>(
                    `.status-panel[data-state="${state}"]`
                )
                if (!animateWizard)
                    return panel?.querySelector<SVGSVGElement>('.status-animation svg')
                return (
                    panel?.querySelector<HTMLCanvasElement>('canvas.animationReady') &&
                    performance
                        .getEntriesByType('resource')
                        .some(({ name }) => name.endsWith(`/lotties/${asset}.lottie`))
                )
            }, `The node wizard did not render the ${state} state`)
        }
        if (
            animateWizard &&
            !required(
                required(wizard).querySelector<HTMLElement>('.step-bars .filled')
            ).getAnimations().length
        )
            throw new Error('The node wizard progress stripes did not animate')
        getButton('Close', wizard).click()
        await until(
            () => !select<HTMLDialogElement>('dialog.node-creation'),
            'The node creation dialog did not close'
        )
        const nodeList = select('main.nodes-page')
        nodeLink.click()
        await until(
            () => select<HTMLDialogElement>('dialog.node-details[open]'),
            'Clicking a node in the list did not open its settings'
        )
        if (
            nodeList !== select('main.nodes-page') ||
            !location.pathname.endsWith('/management/nodes')
        )
            throw new Error('Opening node settings replaced the list behind the dialog')
        const nodeActions = await until(
            () => findButton('More actions', select('.node-details') ?? document),
            'Node actions did not load'
        )
        nodeActions.click()
        const geoButton = await until(() => {
            const button = findButton('GeoCheck')
            return button && !button.disabled && button
        }, 'GeoCheck was unavailable on a supported node')
        geoButton.click()
        const geo = await until(
            () => select<HTMLDialogElement>('.node-details dialog[open]'),
            'GeoCheck dialog did not open'
        )
        getButton('IP address', geo).click()
        const ip = await until(
            () => geo.querySelector<HTMLInputElement>('input[role=combobox]'),
            'GeoCheck IP field did not appear'
        )
        ip.value = '192.0.2.10'
        ip.dispatchEvent(new Event('input', { bubbles: true }))
        await until(
            () => !getButton('Run check', geo).disabled,
            'GeoCheck did not accept the selected IP'
        )
        getButton('Run check', geo).click()
        await until(
            () =>
                geo.querySelector<HTMLCanvasElement>('canvas.ready') &&
                geo.querySelector<HTMLElement>('[role=status]')?.textContent.includes('Running'),
            'GeoCheck did not show the animated progress state'
        )
        await until(
            () =>
                geo.querySelector<HTMLImageElement>('img[alt="GeoCheck"]')?.naturalWidth === 120 &&
                !findButton('Download', geo)?.disabled &&
                findButton('Copy', geo),
            'GeoCheck did not display the SVG report with image export controls'
        )
        let geocheckDownload: Promise<Blob> | undefined
        const interceptGeocheckDownload = (event: MouseEvent) => {
            if (!(event.target instanceof HTMLAnchorElement)) return
            if (!/^geocheck-.*\.png$/.test(event.target.download)) return
            event.preventDefault()
            geocheckDownload = fetch(event.target.href).then((response) => response.blob())
        }
        document.addEventListener('click', interceptGeocheckDownload, true)
        try {
            getButton('Download', geo).click()
            const png = await until(() => geocheckDownload, 'GeoCheck did not export a PNG')
            const bitmap = await createImageBitmap(png)
            try {
                if (png.type !== 'image/png' || bitmap.width <= 120 || bitmap.height <= 80)
                    throw new Error('GeoCheck exported an image without the screenshot frame')
            } finally {
                bitmap.close()
            }
        } finally {
            document.removeEventListener('click', interceptGeocheckDownload, true)
        }
        if (geo.querySelector<HTMLElement>('.trace'))
            throw new Error('The trace was visible on the image tab')
        getButton('Traceroute', geo).click()
        const targets = await until(() => {
            const entries = geo.querySelectorAll<HTMLElement>('.trace-target')
            return entries.length === 2 && entries
        }, 'GeoCheck did not display the trace targets')
        if (
            required(targets[0]).getAttribute('aria-pressed') !== 'true' ||
            !geo.querySelector<HTMLElement>('.trace-detail')?.textContent.includes('Example trace')
        )
            throw new Error('The first route was not selected')
        required(targets[1]).click()
        await until(
            () =>
                required(targets[1]).getAttribute('aria-pressed') === 'true' &&
                geo.querySelector<HTMLElement>('.hop-segment')?.textContent.includes('AS64500') &&
                geo.querySelector<HTMLElement>('.hop-address')?.textContent.includes('192.0.2.1') &&
                !geo.querySelector<HTMLImageElement>('img[alt="GeoCheck"]'),
            'Changing the target did not show its grouped hops'
        )
        getButton('JSON', geo).click()
        await until(
            () =>
                geo
                    .querySelector<HTMLElement>('.json-report')
                    ?.textContent.includes('connectivity'),
            'GeoCheck did not show the JSON tree'
        )
        getButton('Report', geo).click()
        await until(
            () => geo.querySelector<HTMLImageElement>('img[alt="GeoCheck"]')?.naturalWidth === 120,
            'GeoCheck did not return to the report image'
        )
        getButton('Try again', geo).click()
        await until(() => findButton('Run check', geo), 'GeoCheck did not reset its form')
        getButton('Default', geo).click()
        getButton('Run check', geo).click()
        await until(
            () =>
                geo
                    .querySelector<HTMLElement>('[role=alert]')
                    ?.textContent.includes('node disabled'),
            'GeoCheck did not show the failed job message'
        )
        getButton('Close', geo).click()
        await until(() => !geo.isConnected, 'GeoCheck dialog did not close')

        getButton('Metadata').click()
        const metadata = await until(() => {
            const dialog = select<HTMLDialogElement>('.node-details dialog[open]')
            return (
                dialog
                    ?.querySelector<HTMLElement>('.json-report')
                    ?.textContent.includes('fixture-location') && dialog
            )
        }, 'Node metadata did not load')
        getButton('Close', metadata).click()
        await until(() => !metadata.isConnected, 'Metadata dialog did not close')

        getButton('Close', select('.node-details')).click()
        await until(() => !select('.node-details'), 'Node editor did not close')
        for (const [name, source] of [
            ['GeoCheck node', 'local'],
            ['Panel core node', 'panel'],
            ['Legacy node', undefined]
        ]) {
            const link = await until(
                () =>
                    [
                        ...document.querySelectorAll<HTMLAnchorElement>(
                            'main a[href*="/open/node/"]'
                        )
                    ].find((link) => link.textContent.trim().endsWith(required(name))),
                `Missing node: ${name}`
            )
            link.click()
            const coreVersion = await until(
                () => select<HTMLButtonElement>('.node-details button.core-version'),
                'Missing Xray version control'
            )
            const managedLocally = 'Xray Core is managed on the node'
            if (source === 'local') {
                if (!coreVersion.getAttribute('aria-label')?.startsWith(managedLocally))
                    throw new Error('The local core version did not indicate local management')
                if (coreVersion.disabled) throw new Error('The local core details were unavailable')
                coreVersion.click()
                const versions = await until(
                    () => select('dialog[open] .node-versions-body')?.closest('dialog'),
                    'Local core version dialog did not open'
                )
                await until(
                    () =>
                        versions.textContent.includes(managedLocally) &&
                        versions.textContent.includes('CUSTOM_CORE_URL') &&
                        versions.textContent.includes('gowave-node core update'),
                    'Missing local core notice'
                )
                if (findButton('Install now', versions))
                    throw new Error('Local core can be updated')
                const coreTab = getButton('Xray Core', versions)
                coreTab.focus()
                coreTab.dispatchEvent(new KeyboardEvent('keydown', { key: 'Home', bubbles: true }))
                await until(() => {
                    const tab = getButton('Gowave Node Go', versions)
                    return (
                        document.activeElement === tab &&
                        tab.getAttribute('aria-selected') === 'true' &&
                        versions.querySelector('[role=tabpanel]')?.id ===
                            tab.getAttribute('aria-controls')
                    )
                }, 'Home did not select the node releases tab')
            } else {
                if (coreVersion.disabled)
                    throw new Error('Panel and legacy cores must offer updates')
                coreVersion.click()
            }
            const versions = await until(
                () => select('dialog[open] .node-versions-body')?.closest('dialog'),
                'Version dialog did not open'
            )
            const confirm = await until(() => {
                const checkbox = versions.querySelector<HTMLInputElement>('input[name=confirm]')
                return checkbox && !checkbox.disabled && checkbox
            }, 'Update confirmation was unavailable')
            confirm.click()
            const install = await until(() => {
                const button = findButton('Install now', versions)
                return button && !button.disabled && button
            }, 'Confirmation did not enable the update')
            install.click()
            if (source === undefined) {
                await until(
                    () => versions.textContent.includes(managedLocally),
                    '409 did not show the local core notice'
                )
                if (findButton('Install now', versions))
                    throw new Error('409 did not disable core updates')
                getButton('Gowave Node Go', versions).click()
                await until(
                    () => versions.querySelector<HTMLInputElement>('input[name=confirm]:enabled'),
                    'Node update was unavailable after the core conflict'
                )
            } else {
                await until(() => {
                    const alert = versions.querySelector<HTMLElement>('[role=alert]')
                    if (alert) throw new Error(`Update for ${name} failed: ${alert.textContent}`)
                    return versions
                        .querySelector('.node-versions-body [role=status]')
                        ?.textContent.includes('Update accepted.')
                }, `Update for ${name} did not report success`)
            }
            getButton('Close', versions).click()
            await until(() => !versions.isConnected, 'Version dialog did not close')
            getButton('Close', select('.node-details')).click()
            await until(() => !select('.node-details'), 'Node editor did not close')
        }
        get<HTMLAnchorElement>('nav a[href$="/management/settings"]').click()
        const layoutSwitch = await until(
            () => select<HTMLInputElement>('.experimental input[type=checkbox]'),
            'Desktop layout setting did not appear'
        )
        const experimental = select('.experimental')
        if (required(experimental).querySelectorAll('input, [role=checkbox]').length !== 1) {
            throw new Error('Only the legacy layout option should remain')
        }
        getButton('Passkey', select('main')).click()
        const passkeysButton = await until(
            () => findButton('Manage Passkeys', select('main')),
            'The passkey management action did not appear'
        )
        passkeysButton.click()
        const passkeyDrawer = await until(
            () =>
                select<HTMLDialogElement>('dialog[open]')?.textContent.includes(
                    'No passkeys registered yet'
                ) && select<HTMLDialogElement>('dialog[open]'),
            'The passkey drawer did not render its empty state'
        )
        getButton('Close', passkeyDrawer).click()
        await until(() => !passkeyDrawer.isConnected, 'The passkey drawer did not close')
        getButton('Create API token', select('main')).click()
        const tokenForm = await until(
            () => select<HTMLFormElement>('dialog[open] .token-form'),
            'The API token form did not open'
        )
        const tokenName = get<HTMLInputElement>('input[name=tokenName]')
        const lifetime = get<HTMLInputElement>('input[name=expiresInDays]')
        for (const field of [tokenName, lifetime]) {
            const style = getComputedStyle(field)
            if (
                !field.labels?.length ||
                parseFloat(style.paddingInlineStart) < 8 ||
                field.offsetHeight < 32
            )
                throw new Error('Token fields lost their label, padding or control height')
        }
        setValue(tokenName, 'Node logs')
        const nodeGroup = await until(
            () =>
                [...tokenForm.querySelectorAll('button')].find(
                    (button) =>
                        button.querySelector('.resource-name')?.textContent.trim() === 'Nodes'
                ),
            'Node permissions are missing'
        )
        nodeGroup.click()
        await until(() => select('input[name="nodes:logs"]'), 'Node logs scope is missing')
        const logs = get<HTMLInputElement>('input[name="nodes:logs"]')
        const checkUpdates = get<HTMLInputElement>('input[name="nodes:check-updates"]')
        const applyUpdate = get<HTMLInputElement>('input[name="nodes:apply-update"]')
        getButton('Read-only', tokenForm).click()
        await until(
            () => logs.checked && checkUpdates.checked && !applyUpdate.checked,
            'Read-only must allow logs and checks without installing updates'
        )
        const write = required(
            nodeGroup.parentElement?.querySelector<HTMLInputElement>('input[id$="-write"]')
        )
        write.click()
        await until(() => applyUpdate.checked, 'Write permissions did not include node updates')
        getButton('Clear scopes', tokenForm).click()
        await until(
            () => !logs.checked && !checkUpdates.checked && !applyUpdate.checked,
            'Node permissions did not clear'
        )
        logs.click()
        await until(
            () => !getButton('Create', tokenForm).disabled,
            'Selecting logs did not enable token creation'
        )
        getButton('Create', tokenForm).click()
        await until(
            () => select('.one-time-notice'),
            'The token with only node logs was not issued'
        )
        getButton('Close', select('dialog[open]')).click()
        await until(() => !select('dialog[open]'), 'The API token dialog did not close')
        layoutSwitch.click()
        const nodesToggle = await until(
            () =>
                [
                    ...document.querySelectorAll<HTMLButtonElement>(
                        '.sidebar-navigation button[aria-controls]'
                    )
                ].find((button) => button.textContent.trim() === 'Nodes'),
            'The sidebar Nodes disclosure did not appear'
        )
        const preferences = readStorage<{ experimental: { legacyLayoutStyle?: boolean } }>(
            'viewPreferencesStore'
        )?.state
        if (
            !preferences?.experimental.legacyLayoutStyle ||
            Object.keys(preferences.experimental).length !== 1 ||
            'quickLinks' in preferences ||
            'launcherColumns' in preferences ||
            'launcherPosition' in preferences
        ) {
            throw new Error('Saving the layout retained retired frontend preferences')
        }
        const submenu = document.getElementById(nodesToggle.getAttribute('aria-controls') ?? '')
        if (!required(submenu).inert || required(submenu).getBoundingClientRect().height !== 0) {
            throw new Error('Closed Nodes links still occupy space or accept focus')
        }

        const animates = () =>
            required(submenu)
                .getAnimations()
                .some(
                    (animation) =>
                        animation instanceof CSSTransition &&
                        animation.transitionProperty === 'grid-template-rows'
                )
        const reducedMotion = matchMedia('(prefers-reduced-motion: reduce)').matches
        nodesToggle.click()
        if (!reducedMotion) await until(animates, 'Nodes did not animate open')
        await until(
            () =>
                !required(submenu).inert &&
                required(submenu).getBoundingClientRect().height > 0 &&
                !animates(),
            'Nodes submenu did not finish opening'
        )
        nodesToggle.click()
        if (!reducedMotion) await until(animates, 'Nodes did not animate closed')
        await until(
            () => required(submenu).inert && required(submenu).getBoundingClientRect().height === 0,
            'Nodes submenu did not finish closing'
        )
        get<HTMLAnchorElement>('nav a[href$="/management/plugins"]').click()
        const openLists = await until(
            () => findButton('Shared lists'),
            'Shared lists button did not load'
        )
        openLists.click()
        const folder = await until(
            () =>
                select<HTMLDialogElement>('dialog[open]') &&
                findButton('Network · 2', select<HTMLDialogElement>('dialog[open]')),
            'Shared list folder did not load'
        )
        folder.click()
        const listEntry = await until(
            () => select('dialog[open] .list-entry'),
            'Shared list rows did not load'
        )
        if (!listEntry.textContent.includes('ext:Network/'))
            throw new Error('Shared list did not show its full plugin reference')
        getButton('Close', select<HTMLDialogElement>('dialog[open]')).click()
        await until(() => !select<HTMLDialogElement>('dialog[open]'), 'Shared lists did not close')
        get<HTMLAnchorElement>('main a[href*="/management/plugins/"]').click()
        const pluginEditor = await until(
            () => select('.plugin-editor .monaco-editor'),
            'Plugin Monaco input did not mount'
        )
        const editorLine = await until(
            () => pluginEditor.querySelector<HTMLElement>('.view-line'),
            'Plugin Monaco did not render the document'
        )
        editorLine.scrollIntoView({ block: 'center' })
        const { x, y, height } = editorLine.getBoundingClientRect()
        document.body.dataset['editorInput'] = JSON.stringify({
            text: 'dirty-check',
            x: x + 4,
            y: y + height / 2
        })
        await until(
            () =>
                pluginEditor
                    .querySelector<HTMLElement>('.view-lines')
                    ?.textContent?.includes('dirty-check'),
            'Plugin Monaco did not accept browser input'
        )
        const backFromPlugin = findButton('Back')
        required(backFromPlugin).click()
        const unsaved = await until(
            () =>
                [...document.querySelectorAll<HTMLDialogElement>('dialog[open]')].find((entry) =>
                    findButton('Stay', entry)
                ),
            'Unsaved plugin edits did not open a panel confirmation'
        )
        getButton('Stay', unsaved).click()
        await until(() => !unsaved.isConnected, 'Stay did not close the confirmation')
        if (!select('.plugin-editor')) throw new Error('Stay discarded the editor')
        required(backFromPlugin).click()
        const leavePrompt = await until(
            () =>
                [...document.querySelectorAll<HTMLDialogElement>('dialog[open]')].find((entry) =>
                    findButton('Leave', entry)
                ),
            'Second attempt to leave did not open confirmation'
        )
        getButton('Leave', leavePrompt).click()
        await until(
            () => location.pathname === `${scope}dashboard/management/plugins`,
            'Leave did not complete navigation'
        )
        const createPlugin = await until(
            () => select('main') && findButton('Create', select('main')),
            'Plugins did not reopen'
        )
        createPlugin.click()
        const pluginName = await until(
            () => select<HTMLInputElement>('dialog[open] input[placeholder="My Node Plugin"]'),
            'The plugin creation form did not open'
        )
        if (
            document.activeElement !== pluginName ||
            !pluginName.required ||
            pluginName.validity.valid
        )
            throw new Error('The plugin name was not focused and required')
        pluginName.value = 'x'
        pluginName.dispatchEvent(new Event('input', { bubbles: true }))
        getButton('Create', pluginName.closest('dialog')).click()
        await until(
            () =>
                pluginName
                    .closest('dialog')
                    ?.querySelector<HTMLElement>('[role=alert]')
                    ?.textContent.includes('at least 2'),
            'An invalid plugin name did not show a readable validation error'
        )
        pluginName.value = 'New plugin'
        pluginName.dispatchEvent(new Event('input', { bubbles: true }))
        getButton('Create', pluginName.closest('dialog')).click()
        await until(
            () =>
                location.pathname ===
                    `${scope}dashboard/management/plugins/11111111-4444-4111-8111-111111111111` &&
                select('.plugin-editor'),
            'Creating a plugin did not open its editor'
        )
        await until(() => select('.plugin-editor .view-lines'), 'Plugin editor did not load')
        if (!findButton('Save', select('.plugin-editor'))?.disabled)
            throw new Error('The plugin editor allowed saving an unchanged document')
        getButton('Back').click()
        await until(
            () => location.pathname === `${scope}dashboard/management/plugins`,
            'The created plugin editor did not return to the list'
        )
        const deviceInspector = await until(
            () =>
                select<HTMLAnchorElement>(
                    'nav.sidebar-navigation a[href$="/tools/hwid-inspector"]'
                ),
            'The sidebar did not expose the HWID Inspector'
        )
        deviceInspector.click()
        const platform = await until(
            () => select<HTMLButtonElement>('#hwid-platforms + .platform-grid button'),
            'The device platform card did not render'
        )
        const inspectorPanel = select('.inspector-panel')
        const fullscreenEnabled = Object.getOwnPropertyDescriptor(document, 'fullscreenEnabled')
        Object.defineProperty(document, 'fullscreenEnabled', { configurable: true, value: false })
        try {
            getButton('Fullscreen', inspectorPanel).click()
            await until(
                () =>
                    required(inspectorPanel).classList.contains('table-fullscreen') &&
                    getComputedStyle(required(inspectorPanel)).position === 'fixed',
                'The table did not enter CSS fullscreen without the Fullscreen API'
            )
            document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
            await until(
                () => !required(inspectorPanel).classList.contains('table-fullscreen'),
                'Escape did not exit CSS fullscreen'
            )
        } finally {
            if (fullscreenEnabled)
                Object.defineProperty(document, 'fullscreenEnabled', fullscreenEnabled)
            else Reflect.deleteProperty(document, 'fullscreenEnabled')
        }
        if (
            !platform.textContent.includes('Fixture client') ||
            platform.textContent.includes('Rare client')
        ) {
            throw new Error('The device platform card showed the wrong app preview')
        }
        platform.click()
        const platformDialog = await until(
            () => select<HTMLDialogElement>('dialog[open]'),
            'The device app breakdown did not open'
        )
        if (!platformDialog.textContent.includes('Rare client')) {
            throw new Error('The device app breakdown omitted a rare app')
        }
        getButton('Close', platformDialog).click()
        await until(() => !platformDialog.isConnected, 'The device app breakdown did not close')
        const leaders = await until(
            () => select('section[aria-label="Top users by devices"]:has(.page-range)'),
            'The device leaderboard did not load'
        )
        const platformBounds = required(platform.closest('section')).getBoundingClientRect()
        const leadersBounds = leaders.getBoundingClientRect()
        if (
            leadersBounds.top < platformBounds.bottom ||
            leadersBounds.width < platformBounds.width - 1
        ) {
            throw new Error('The device leaderboard did not span its own row below the platforms')
        }
        if (leaders.querySelectorAll<HTMLElement>('tbody tr').length !== 5) {
            throw new Error('The device leaderboard did not show five users on the first page')
        }
        getButton('Next', leaders).click()
        await until(
            () => leaders.querySelector('tbody')?.textContent.includes('device-user-6'),
            'The device leaderboard did not load the second page'
        )
        await chooseOption('Users per page', '10', leaders)
        await until(
            () => leaders.querySelectorAll<HTMLElement>('tbody tr').length === 6,
            'Changing the leaderboard page size did not return to the first page'
        )
        const hwidPath = location.pathname
        getButton('View user', leaders).click()
        const leaderProfile = await until(() => {
            const dialog = select<HTMLDialogElement>('dialog[open]')
            return dialog?.textContent.includes('fixture-42') ? dialog : null
        }, 'Opening an HWID leaderboard entry did not open its profile')
        if (location.pathname !== hwidPath)
            throw new Error('The HWID leaderboard navigated away from its page')
        getButton('Close', leaderProfile).click()
        await until(
            () =>
                !leaderProfile.isConnected &&
                leaders.querySelectorAll<HTMLElement>('tbody tr').length === 6,
            'Closing the user profile lost the leaderboard state'
        )

        get<HTMLAnchorElement>('nav.sidebar-navigation a[href$="/tools/srh-inspector"]').click()
        const hourly = await until(() => {
            const chart = select('#hourly-request-heading + .hourly-chart')
            return chart?.querySelectorAll<HTMLElement>('.highcharts-series .highcharts-point')
                .length === 3
                ? chart
                : null
        }, 'The subscription history chart did not render three hours')
        await until(
            () =>
                [...hourly.querySelectorAll<HTMLElement>('.highcharts-axis-title')].some(
                    (title) => title.textContent === 'Requests'
                ) &&
                hourly.querySelector<HTMLElement>('.highcharts-root')?.getAttribute('height') ===
                    '300',
            'The subscription history chart did not inherit the reference axes and height'
        )
        const historyRow = await until(
            () => select('.inspector-panel tbody tr:has(a[aria-label="IP info"])'),
            'The history row did not offer an IP information link'
        )
        const historyIp = historyRow.querySelector<HTMLAnchorElement>('a[aria-label="IP info"]')
        if (
            required(historyIp).href !== 'https://ipinfo.io/2001%3Adb8%3A%3A42' ||
            required(historyIp).target !== '_blank' ||
            !select<HTMLButtonElement>('.inspector-panel button[aria-label="IP info"]:disabled')
        ) {
            throw new Error('Inspector IP controls did not handle IPv6 and missing addresses')
        }
        const historyPath = location.pathname
        getButton('View user', historyRow).click()
        const inspectorUser = await until(() => {
            const dialog = select<HTMLDialogElement>('dialog[open]')
            return dialog?.textContent.includes('fixture-42') ? dialog : null
        }, 'Opening an Inspector row did not load its user profile')
        if (location.pathname !== historyPath || !historyRow.isConnected) {
            throw new Error('The user profile replaced the Inspector page')
        }
        getButton('Close', inspectorUser).click()
        await until(() => !inspectorUser.isConnected, 'The Inspector user profile did not close')

        get<HTMLAnchorElement>(
            'nav.sidebar-navigation a[href$="/tools/torrent-blocker-reports"]'
        ).click()
        const rawButton = await until(
            () => findButton('Raw Report'),
            'The Torrent Blocker report did not have a JSON action'
        )
        const reportRow = rawButton.closest('tr')
        const reportedNode = required(reportRow).querySelector<HTMLButtonElement>(
            'button.cell[title="GeoCheck node"]'
        )
        if (reportedNode?.querySelector<HTMLElement>('.cell-prefix')?.textContent !== '🇺🇸')
            throw new Error('The report did not show the node country flag')
        const nodeName = reportedNode.querySelector<HTMLElement>('.cell-value')
        if (nodeName?.textContent !== 'GeoCheck node')
            throw new Error('The report did not render the complete node name')
        if (nodeName.scrollWidth > nodeName.clientWidth)
            throw new Error('The report truncated a short node name beside its country flag')
        let copiedNode: string | undefined
        const originalClipboard = navigator.clipboard.writeText
        navigator.clipboard.writeText = (value) => {
            copiedNode = value
            return Promise.resolve()
        }
        try {
            reportedNode.click()
            await until(() => copiedNode, 'The report node name was not copied')
            if (copiedNode !== 'GeoCheck node')
                throw new Error('Copying the node name included its country flag')
        } finally {
            navigator.clipboard.writeText = originalClipboard
        }
        rawButton.click()
        const rawReport = await until(
            () => select('dialog[open] .json-report'),
            'The Torrent Blocker report did not open its JSON dialog'
        )
        const xrayBranch = [...rawReport.querySelectorAll<HTMLElement>('details > summary')]
            .find((summary) => summary.textContent.includes('xrayReport'))
            ?.closest('details')
        if (
            !xrayBranch?.open ||
            !xrayBranch.textContent.includes('bittorrent') ||
            !rawReport.textContent.includes('2026-05-01T11:00:00.000Z')
        ) {
            throw new Error(
                'The JSON report omitted fields or formatted its timestamps incorrectly'
            )
        }
        required(xrayBranch.querySelector('summary')).click()
        if (xrayBranch.open) throw new Error('The JSON report branch did not collapse')
        getButton('Close', rawReport.closest('dialog')).click()
        await until(() => !rawReport.isConnected, 'The JSON report did not close')

        nodesToggle.click()
        const usageLink = await until(
            () =>
                select<HTMLAnchorElement>(
                    'nav.sidebar-navigation a[href$="/management/stats/nodes"]:not([inert] *)'
                ),
            'The sidebar did not expose node statistics'
        )
        usageLink.click()
        const trafficBar = await until(() => {
            const point = select('.daily .highcharts-series .highcharts-point')
            return point && point.getBoundingClientRect().width > 0 ? point : null
        }, 'Node traffic statistics did not render the stacked chart')
        trafficBar.scrollIntoView({ block: 'center' })
        const bar = trafficBar.getBoundingClientRect()
        const pointEvent = {
            bubbles: true,
            clientX: bar.left + bar.width / 2,
            clientY: bar.top + bar.height / 2
        }
        trafficBar.dispatchEvent(new MouseEvent('mouseover', pointEvent))
        await until(
            () => select('.daily .highcharts-tooltip')?.textContent.includes('GeoCheck node'),
            'The chart tooltip did not show the hovered node'
        )
        trafficBar.dispatchEvent(new MouseEvent('click', pointEvent))
        const trafficDetails = await until(
            () => select('dialog[open] .details')?.closest('dialog'),
            'Clicking a traffic bar did not open its day'
        )
        const trafficRows = [...trafficDetails.querySelectorAll<HTMLElement>('tbody tr')].map(
            (row) => row.textContent.trim()
        )
        if (
            trafficRows.length !== 2 ||
            !trafficRows.some((row) => row.includes('GeoCheck node')) ||
            !trafficRows.some((row) => row.includes('Panel core node'))
        ) {
            throw new Error('The day breakdown did not include both nodes in the stack')
        }
        getButton('Close', trafficDetails).click()
        await until(() => !trafficDetails.isConnected, 'Traffic detail did not close')

        const rangeRequests = () =>
            performance
                .getEntriesByType('resource')
                .map(({ name }) => new URL(name))
                .filter(({ pathname }) => pathname === '/api/bandwidth-stats/nodes/')
        const selectTrafficRange = async () => {
            get<HTMLButtonElement>('.range > button').click()
            return await until(
                () => select<HTMLDialogElement>('dialog.range-dialog[open]'),
                'The traffic date range did not open its calendar'
            )
        }
        const rangeDialog = await selectTrafficRange()
        const [earlierDate, laterDate] =
            rangeDialog.querySelectorAll<HTMLElement>('[data-date]:enabled')
        const requestsBefore = rangeRequests().length
        required(laterDate).click()
        await until(
            () => rangeDialog.open && required(laterDate).getAttribute('aria-pressed') === 'true',
            'The first calendar click did not mark the start of a draft range'
        )
        if (rangeRequests().length !== requestsBefore) {
            throw new Error('Selecting only the start date submitted a traffic range')
        }
        required(earlierDate).click()
        await until(
            () =>
                !rangeDialog.open &&
                rangeRequests()
                    .slice(requestsBefore)
                    .some(
                        ({ searchParams }) =>
                            searchParams.get('start') === required(earlierDate).dataset['date'] &&
                            searchParams.get('end') === required(laterDate).dataset['date']
                    ),
            'The traffic calendar did not send the ordered date range'
        )
        const sameDayDialog = await selectTrafficRange()
        const sameDay = sameDayDialog.querySelector<HTMLElement>('[data-date]:enabled')
        required(sameDay).click()
        required(sameDay).click()
        await until(
            () =>
                !sameDayDialog.open &&
                rangeRequests().some(
                    ({ searchParams }) =>
                        searchParams.get('start') === required(sameDay).dataset['date'] &&
                        searchParams.get('end') === required(sameDay).dataset['date']
                ),
            'The traffic calendar did not accept a single day'
        )
        const presetDialog = await selectTrafficRange()
        getButton('Current month', presetDialog).click()
        const now = new Date()
        const prefix = `${now.getFullYear()}-${String(now.getMonth() + 1).padStart(2, '0')}-`
        await until(
            () =>
                !presetDialog.open &&
                rangeRequests().some(
                    ({ searchParams }) =>
                        searchParams.get('start') === `${prefix}01` &&
                        searchParams.get('end') ===
                            `${prefix}${String(now.getDate()).padStart(2, '0')}`
                ),
            'The current month preset did not apply through today'
        )

        const metricsLink = select<HTMLAnchorElement>(
            'nav.sidebar-navigation a[href$="/management/metrics/nodes"]'
        )
        required(metricsLink).click()
        const metricsCards = await until(() => {
            const cards = [...document.querySelectorAll<HTMLElement>('main.metrics-page article')]
            return cards.length === 3 && cards
        }, 'Node Metrics did not render the fixture nodes')
        const [geoMetrics, panelMetrics, legacyMetrics] = metricsCards
        await until(() => {
            const first = required(geoMetrics).getBoundingClientRect()
            const second = required(panelMetrics).getBoundingClientRect()
            const third = required(legacyMetrics).getBoundingClientRect()
            return matchMedia('(width > 64em)').matches
                ? first.top === second.top &&
                      first.left < second.left &&
                      third.left === second.left &&
                      third.top < first.bottom
                : first.top < second.top &&
                      second.top < third.top &&
                      first.left === second.left &&
                      second.left === third.left
        }, 'Node Metrics did not use the expected card layout')
        const metricsSource = select('.metrics-source')
        const metricsInfo = findButton('Additional Information', metricsSource)
        required(metricsInfo).click()
        await until(
            () =>
                getComputedStyle(
                    required(required(metricsSource).querySelector<HTMLElement>('[role=tooltip]'))
                ).visibility === 'visible' &&
                required(metricsSource).textContent.includes('Node startup'),
            'The Prometheus tooltip did not open'
        )
        const inboundTraffic = required(geoMetrics).querySelector<HTMLElement>(
            '[aria-label="Inbound Traffic"]'
        )
        const outbound = required(geoMetrics).querySelector<HTMLElement>(
            '[aria-label="Outbound Traffic"]'
        )
        if (
            !required(geoMetrics).textContent.includes('Fixture Hosting') ||
            !required(inboundTraffic).textContent.includes('12.5 MiB') ||
            required(inboundTraffic).textContent.includes('idle-inbound') ||
            !required(outbound).textContent.includes('4 KiB') ||
            !required(panelMetrics).textContent.includes('No inbound traffic data')
        ) {
            throw new Error('The metrics cards omitted traffic, provider or empty state details')
        }
        getButton('Show zero values', geoMetrics).click()
        await until(
            () =>
                required(inboundTraffic).textContent.includes('idle-inbound') &&
                required(inboundTraffic).textContent.includes('0 B'),
            'The zero-value control did not reveal the idle inbound'
        )
        getButton('Hide zero values', geoMetrics).click()
        await until(
            () => !required(inboundTraffic).textContent.includes('idle-inbound'),
            'The zero-value control did not hide the idle inbound'
        )
        const metricsPath = location.pathname
        getButton('GeoCheck node', geoMetrics).click()
        const metricsNodeDialog = await until(
            () => select<HTMLDialogElement>('dialog.node-details[open]'),
            'The metrics card did not open the node dialog'
        )
        getButton('Close', metricsNodeDialog).click()
        await until(
            () =>
                !metricsNodeDialog.open &&
                location.pathname === metricsPath &&
                required(geoMetrics).isConnected,
            'Closing the node dialog did not return to the metrics cards'
        )

        get<HTMLAnchorElement>('nav.sidebar-navigation a[href$="/crm/infra-billing"]').click()
        const billingDate = await until(
            () => select('section[aria-labelledby=billing-nodes] .billing-date'),
            'The billing node card did not load'
        )
        await until(
            () =>
                select(
                    'section[aria-labelledby=billing-history] .billing-card'
                )?.textContent.includes('$12.50') &&
                select(
                    'section[aria-labelledby=billing-providers] .billing-card'
                )?.textContent.includes('Fixture Hosting'),
            'Billing cards omitted the invoice or provider details'
        )
        billingDate.click()
        const dateInput = await until(
            () => select<HTMLInputElement>('dialog[open] input[name=date]'),
            'The billing date did not open its editor'
        )
        if (dateInput.value !== '2025-05-02') {
            throw new Error('The billing date editor opened on the wrong day')
        }
        const billingDialog = dateInput.closest('dialog')
        getButton('Next month', billingDialog).click()
        await until(
            () =>
                dateInput.value === '2025-06-02' &&
                required(billingDialog)
                    .querySelector<HTMLElement>('[data-date="2025-06-02"]')
                    ?.getAttribute('aria-pressed') === 'true' &&
                required(
                    required(billingDialog).querySelector<HTMLInputElement>(
                        'input[name=currentDate]'
                    )
                ).value === '2 May 2025',
            'The next month preset did not update the selection and retain the current date'
        )
        getButton('Update', billingDialog).click()
        await until(
            () =>
                !select<HTMLDialogElement>('dialog[open]') &&
                select('.billing-date')?.textContent.includes('2 June 2025'),
            'The calendar did not save the new billing day and refresh the card'
        )
        getButton('Bill record').click()
        const providerSearch = await until(
            () => select<HTMLInputElement>('dialog[open] [role=combobox]'),
            'The bill record editor did not show the provider search'
        )
        providerSearch.click()
        providerSearch.value = 'Hosting'
        providerSearch.dispatchEvent(new Event('input', { bubbles: true }))
        const providerOption = await until(
            () => select('dialog[open] [role=option]'),
            'Searching billing providers did not show a matching option'
        )
        providerOption.click()
        await until(
            () =>
                required(
                    required(providerSearch.closest('dialog')).querySelector<HTMLInputElement>(
                        'input[name=provider]'
                    )
                ).value,
            'Choosing a billing provider did not set its UUID'
        )
        getButton('Close', providerSearch.closest('dialog')).click()
        await until(
            () => !select<HTMLDialogElement>('dialog[open]'),
            'The bill record editor did not close'
        )

        get<HTMLAnchorElement>(
            'nav.sidebar-navigation a[href$="/management/subscription-settings"]'
        ).click()
        const toggle = await until(
            () => select<HTMLInputElement>('input[role=switch][name=randomizeHosts]'),
            'Subscription settings did not load'
        )
        required(required(toggle.labels)[0]).click()
        await until(
            () => toggle.checked && toggle.getAttribute('aria-checked') === 'true',
            'The visible label did not activate the subscription switch'
        )
        const tabs = [...document.querySelectorAll<HTMLElement>('main [role=tab]')]
        required(tabs[0]).focus()
        required(tabs[0]).dispatchEvent(
            new KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true })
        )
        const panelFor = (tab: Element) =>
            document.getElementById(tab.getAttribute('aria-controls') ?? '')
        await until(
            () => document.activeElement === tabs[1] && !required(panelFor(tabs[1])).hidden,
            'ArrowRight did not activate the next subscription tab'
        )
        const remarks = panelFor(required(tabs[1]))
        const firstCategory = required(remarks).querySelector<HTMLElement>('.remark-groups section')
        getButton('Add', firstCategory).click()
        await until(
            () =>
                required(firstCategory).querySelectorAll<HTMLInputElement>(
                    'input[name=HWIDMaxDevicesExceeded]'
                ).length === 2,
            'Adding a remark did not extend its category'
        )
        required(tabs[1]).dispatchEvent(new KeyboardEvent('keydown', { key: 'End', bubbles: true }))
        const headers = panelFor(required(tabs[2]))
        await until(
            () => document.activeElement === tabs[2] && !required(headers).hidden,
            'End did not activate the response headers tab'
        )
        getButton('Add header', headers).click()
        await until(
            () => required(headers).querySelector<HTMLInputElement>('input[name=headerName]'),
            'Adding a response header from the footer did not create a field'
        )
        required(tabs[0]).click()
        await until(
            () =>
                !required(panelFor(required(tabs[0]))).hidden &&
                required(remarks).hidden &&
                required(headers).hidden &&
                toggle.checked,
            'Switching tabs discarded the subscription draft'
        )

        get<HTMLAnchorElement>('nav.sidebar-navigation a[href$="/management/users"]').click()
        await until(
            () => select('.users-panel .user-row'),
            'The users table did not replace the initial loading state'
        )
        const refreshUsers = findButton('Update', select('.users-panel .table-title'))
        await until(
            () => !required(refreshUsers).disabled,
            'The users table did not settle before refresh'
        )
        required(refreshUsers).click()
        await until(
            () =>
                required(refreshUsers).disabled &&
                required(refreshUsers).getAttribute('aria-busy') === 'true',
            'Refreshing users did not show a busy button'
        )
        await until(() => !required(refreshUsers).disabled, 'The refresh button remained busy')
        const bulkEdit = await until(() => findButton('Bulk edit'), 'User bulk edit did not load')
        bulkEdit.click()
        const bulkDialog = await until(
            () => select<HTMLDialogElement>('dialog.bulk-edit[open]'),
            'User bulk edit did not open'
        )
        if (
            bulkDialog.querySelector<HTMLElement>('h2')?.textContent !== 'Update users' ||
            bulkDialog.querySelectorAll<HTMLElement>('.form-card').length !== 4 ||
            !bulkDialog.querySelector<HTMLInputElement>('input[name=trafficLimitBytes]')
        ) {
            throw new Error('The user bulk edit shortcut did not open the edit form')
        }
        required(
            bulkDialog.querySelector<HTMLInputElement>('input[name=trafficLimitBytes]')
        ).value = '1.5'
        await chooseOption('Traffic unit', 'MiB', bulkDialog)
        const clearEmail = findButton('Clear Email', bulkDialog)
        required(clearEmail).click()
        await until(
            () => required(clearEmail).getAttribute('aria-pressed') === 'true',
            'The edit form did not keep an explicit clear'
        )
        getButton('Update', bulkDialog).click()
        await confirmAction()
        await until(() => !bulkDialog.isConnected, 'A successful bulk edit did not close')

        const usernameMenu = await until(
            () => findButton('Column actions for Username'),
            'Users table did not render its column actions'
        )
        const usernameHeader = usernameMenu.closest('th')
        usernameMenu.click()
        const columnActions = await until(
            () => select('[role=menu][aria-label="Column actions for Username"]:popover-open'),
            'Username column actions did not open'
        )
        getButton('Sort by Username ascending', columnActions).click()
        await until(
            () => required(usernameHeader).getAttribute('aria-sort') === 'ascending',
            'Sorting from the column menu did not update the header'
        )

        const width = required(usernameHeader).getBoundingClientRect().width
        const resize = findButton('Resize Username', usernameHeader)
        required(resize).dispatchEvent(
            new KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true })
        )
        await until(
            () => required(usernameHeader).getBoundingClientRect().width === width + 16,
            'Resizing did not change the column width'
        )
        const readUserTable = () =>
            readStorage<{
                columnSize?: { username?: number }
                columnFilter?: { id: string; value: unknown }[]
            }>('x-rmnw-users-table')?.state
        if (readUserTable()?.columnSize?.username !== width + 16) {
            throw new Error('The column width was not persisted')
        }

        const status = select<HTMLInputElement>('thead #user-filter-status')
        required(status).click()
        const statusOptions = await until(
            () => select('[role=listbox][aria-label="Filter Status"]:popover-open'),
            'Status options did not open above the scrollable table'
        )
        const statusOrder = Array.from(
            statusOptions.querySelectorAll<HTMLElement>('[role=option]'),
            (option) => option.textContent.trim()
        )
        if (statusOrder.join(',') !== 'ACTIVE,DISABLED,EXPIRED,LIMITED') {
            throw new Error(`Unexpected status option order: ${statusOrder}`)
        }
        required(status).focus()
        const press = (element: Element, key: string) =>
            element.dispatchEvent(
                new KeyboardEvent('keydown', { key, cancelable: true, bubbles: true })
            )
        press(required(status), 'ArrowDown')
        await until(() => {
            const active = document.getElementById(
                required(status).getAttribute('aria-activedescendant') ?? ''
            )
            return document.activeElement === status && active?.textContent.trim() === 'ACTIVE'
        }, 'The status combobox did not retain input focus and highlight Active')
        press(required(status), 'Enter')
        await until(
            () => required(status).value === 'ACTIVE' && !statusOptions.isConnected,
            'Selecting a status did not apply and close the filter'
        )
        if (
            !readUserTable()?.columnFilter?.some(
                ({ id, value }) => id === 'status' && value === 'ACTIVE'
            )
        ) {
            throw new Error('The status filter was not persisted')
        }

        const userPageSize = select<HTMLInputElement>('input[aria-label="Rows per page"]')
        required(userPageSize).focus()
        required(userPageSize).click()
        const sizes = await until(
            () =>
                document.getElementById(required(userPageSize).getAttribute('aria-controls') ?? ''),
            'Rows per page options did not open'
        )
        if (
            Array.from(sizes.querySelectorAll<HTMLElement>('[role=option]'), (option) =>
                option.textContent.trim()
            ).join(',') !== '5,10,15,20,25,30,50,100'
        ) {
            throw new Error('Rows per page did not expose the React page sizes')
        }
        press(required(userPageSize), 'ArrowDown')
        press(required(userPageSize), 'ArrowDown')
        press(required(userPageSize), 'Enter')
        await until(
            () => required(userPageSize).value === '50' && document.activeElement === userPageSize,
            'Keyboard pagination did not change 25 to 50 and retain focus'
        )
        required(userPageSize).click()
        await until(
            () => required(userPageSize).getAttribute('aria-expanded') === 'true',
            'Page size did not reopen'
        )
        press(required(userPageSize), 'ArrowUp')
        press(required(userPageSize), 'ArrowUp')
        press(required(userPageSize), 'Enter')
        await until(() => required(userPageSize).value === '25', 'Page size did not return to 25')

        const columns = findButton('Show/Hide columns')
        required(columns).click()
        const columnList = await until(
            () => select('[role=menu][aria-label="Show/Hide columns"]:popover-open'),
            'Column visibility controls did not open'
        )
        if (document.activeElement !== columnList)
            throw new Error('Column visibility did not focus its menu')
        getButton('Hide all', columnList).click()
        await until(
            () =>
                !required(usernameHeader).isConnected &&
                select<HTMLInputElement>('thead input[type=checkbox]'),
            'Hiding data columns removed the selection control'
        )
        getButton('Show all', columnList).click()
        await until(
            () => findButton('Column actions for Status'),
            'Show all did not restore Status'
        )
        required(columns).click()
        const restoredStatus = select<HTMLInputElement>('thead #user-filter-status')

        const templatesButton = findButton('Templates', select('.table-title'))
        const findTemplates = () => select('[role=menu][aria-label=Templates]:popover-open')
        required(templatesButton).click()
        const templateMenu = await until(findTemplates, 'Templates menu did not open')
        getButton('Save', templateMenu).click()
        const saveView = await until(
            () => select<HTMLDialogElement>('dialog.save-user-view[open]'),
            'Save template did not open'
        )
        const templateName = saveView.querySelector('input')
        if (document.activeElement !== templateName || !getButton('Save', saveView).disabled) {
            throw new Error('The template dialog did not focus its required name')
        }
        templateName.value = '  Active users  '
        templateName.dispatchEvent(new Event('input', { bubbles: true }))
        getButton('teal', saveView).click()
        await until(() => !getButton('Save', saveView).disabled, 'Template name was not accepted')
        getButton('Save', saveView).click()
        await until(() => !saveView.isConnected, 'Saving a template did not dismiss the modal')
        const readTemplates = () =>
            readStorage<{ templates?: { name: string; color: string }[] }>(
                'x-rmnw-users-table-templates'
            )?.state?.templates
        const [savedView] = readTemplates() ?? []
        if (savedView?.name !== 'Active users' || savedView.color !== 'teal') {
            throw new Error('The template did not persist the trimmed name and selected color')
        }
        getButton('Clear filter status').click()
        await until(() => !required(restoredStatus).value, 'Status did not clear')
        required(templatesButton).click()
        const applyView = await until(
            () => findTemplates() && findButton('Active users', findTemplates()),
            'Saved template was missing from the menu'
        )
        applyView.click()
        await until(
            () => required(restoredStatus).value === 'ACTIVE' && !findTemplates(),
            'Applying the template did not restore its filter'
        )
        required(templatesButton).click()
        const deleteView = await until(
            () => findTemplates() && findButton('Delete Active users', findTemplates()),
            'Template deletion control did not appear'
        )
        deleteView.click()
        await until(() => readTemplates()?.length === 0, 'Deleting the template did not persist')
        required(templatesButton).click()

        const firstUser = select<HTMLInputElement>('tbody input[aria-label="Toggle select row"]')
        required(firstUser).click()
        const selected = await until(
            () => select('.selection-summary'),
            'Selecting a user did not show the selection toolbar'
        )
        getButton('Select all', selected).click()
        await until(
            () =>
                required(
                    selected.querySelector<HTMLElement>('[role=status]')
                ).textContent.trim() === 'Selected: 2',
            'Select all did not add the other row'
        )
        getButton('Clear selection', selected).click()
        await until(
            () => !selected.isConnected && !required(firstUser).checked,
            'Clear selection did not clear the rows'
        )
        required(firstUser).click()
        const actions = await until(
            () => findButton('Actions', select('.users-panel')),
            'Selected actions did not appear'
        )
        actions.click()
        const actionDialog = await until(
            () => select<HTMLDialogElement>('dialog.bulk-users[open]'),
            'Selected bulk actions did not open'
        )
        getButton('Reset traffic', actionDialog).click()
        await until(
            () => getButton('Reset traffic', actionDialog).getAttribute('aria-pressed') === 'true',
            'Reset traffic skipped the confirmation state'
        )
        getButton('Extend expiration date', actionDialog).click()
        const extend = await until(
            () => select<HTMLInputElement>('dialog[open] input[name=extendDays]'),
            'Extend expiration did not ask for a day count'
        )
        extend.value = '3'
        getButton('Extend', extend.closest('dialog')).click()
        await until(
            () => !actionDialog.isConnected && !required(firstUser).checked,
            'A successful selected action did not clear the selection'
        )

        function openPanelRoute(path: string) {
            const link = document.createElement('a')
            link.href = scope + path
            document.body.append(link)
            link.click()
            link.remove()
        }
        openPanelRoute('dashboard/management/')
        await until(
            () => location.pathname === `${scope}dashboard/management/users`,
            'The management index did not redirect'
        )
        openPanelRoute('dashboard/')
        await until(() => select('.home .metrics'), 'Home statistics did not load')
        if (location.pathname !== `${scope}dashboard/home`)
            throw new Error('The dashboard index did not redirect')
        await until(
            () =>
                performance.getEntriesByType('resource').filter(({ name }) => {
                    const url = new URL(name)
                    return url.pathname === '/api/system/stats'
                }).length >= 2,
            'Home statistics were not refreshed'
        )
        await new Promise((resolve) => setTimeout(resolve, 100))
        if (!select('.home .metrics'))
            throw new Error('A failed background refresh hid the loaded home statistics')

        for (const [path, expected] of [
            ['dashboard/open/unknown/42', 'dashboard/home'],
            ['dashboard/open/node/invalid', 'dashboard/management/nodes'],
            ['dashboard/templates/mihomo', 'dashboard/home'],
            ['dashboard/templates/unknown', 'dashboard/home']
        ]) {
            openPanelRoute(required(path))
            await until(() => location.pathname === scope + expected, `Wrong redirect for ${path}`)
        }
        for (const entity of ['nodes', 'hosts']) {
            openPanelRoute(`dashboard/management/${entity}/new`)
            await until(
                () => select('main h1')?.textContent === 'Nothing to see here',
                `A standalone create route still exists for ${entity}`
            )
            getButton('Take me back to home page').click()
            await until(
                () => location.pathname === `${scope}dashboard/home`,
                'Could not return home'
            )
        }

        openPanelRoute('dashboard/templates/MIHOMO')
        const createTemplate = await until(
            () =>
                location.pathname === `${scope}dashboard/templates/MIHOMO` &&
                findButton('Create', select('main')),
            'The Mihomo template list did not load'
        )
        createTemplate.click()
        const newTemplateName = await until(
            () => select<HTMLInputElement>('dialog[open] input[placeholder="My Mihomo template"]'),
            'The template creation form did not open'
        )
        if (
            document.activeElement !== newTemplateName ||
            !newTemplateName.required ||
            newTemplateName.validity.valid
        )
            throw new Error('The template name was not focused and required')
        newTemplateName.value = 'New template'
        newTemplateName.dispatchEvent(new Event('input', { bubbles: true }))
        getButton('Create', newTemplateName.closest('dialog')).click()
        await until(
            () =>
                location.pathname === `${scope}dashboard/templates/MIHOMO/${mihomoUuid}` &&
                select('main h1')?.textContent === 'New template',
            'Creating a template did not open its editor'
        )
        for (const { type, uuid, syntaxError } of templateValidationCases) {
            const path = `dashboard/templates/${type}/${uuid}`
            openPanelRoute(path)
            await until(() => location.pathname === scope + path, `Did not open ${type} template`)
            await until(
                () => {
                    const diagnostics =
                        document.querySelectorAll<HTMLElement>('.editor-diagnostics li')
                    return [...diagnostics].some((item) => {
                        if (syntaxError) return !item.classList.contains('warning')
                        const expected = type === 'SINGBOX' ? 'warn' : '65535'
                        return (
                            /^\d+:\d+ /.test(item.textContent.trim()) &&
                            item.textContent.includes(expected)
                        )
                    })
                },
                `The ${type} editor did not show the ${syntaxError ? 'syntax' : 'schema'} diagnostic`
            )
        }

        openPanelRoute('dashboard/management/internal-squads')
        await until(
            () => location.pathname === `${scope}dashboard/management/internal-squads`,
            'Internal squads route did not open'
        )
        const createInternal = await until(
            () => findButton('Create'),
            'Internal squads did not load'
        )
        createInternal.click()
        const internalName = await until(
            () => select<HTMLInputElement>('dialog[open] input[name=name]'),
            'The internal squad creation form did not open'
        )
        if (!getButton('Create', internalName.closest('dialog')).disabled)
            throw new Error('An empty internal squad name was accepted')
        internalName.value = 'Invalid!'
        internalName.dispatchEvent(new Event('input', { bubbles: true }))
        await until(
            () => getButton('Create', internalName.closest('dialog')).disabled,
            'An invalid internal squad name was accepted'
        )
        internalName.value = 'New internal squad'
        internalName.dispatchEvent(new Event('input', { bubbles: true }))
        await until(
            () => !getButton('Create', internalName.closest('dialog')).disabled,
            'Internal squad name was rejected'
        )
        getButton('Create', internalName.closest('dialog')).click()
        const createdInternal = await until(
            () => select<HTMLDialogElement>('dialog.squad-inbounds[open]'),
            'Creating an internal squad did not open inbound selection'
        )
        getButton('Close', createdInternal).click()
        await until(() => !createdInternal.isConnected, 'Internal squad editor did not close')

        openPanelRoute('dashboard/management/external-squads')
        await until(
            () =>
                location.pathname === `${scope}dashboard/management/external-squads` &&
                select('main h1')?.textContent === 'External Squads',
            'External squads route did not open'
        )
        const createExternal = await until(
            () => findButton('Create'),
            'External squads did not load'
        )
        createExternal.click()
        const externalName = await until(
            () => select<HTMLInputElement>('dialog[open] input[name=name]'),
            'The external squad creation form did not open'
        )
        externalName.value = 'New external squad'
        externalName.dispatchEvent(new Event('input', { bubbles: true }))
        await until(
            () => !getButton('Create', externalName.closest('dialog')).disabled,
            'External squad name was rejected'
        )
        getButton('Create', externalName.closest('dialog')).click()
        await until(
            () =>
                location.pathname === `${scope}dashboard/open/external-squad/${externalUuid}` &&
                select<HTMLDialogElement>('dialog.external-squad-drawer[open]'),
            'Creating an external squad did not open its editor'
        )

        openPanelRoute('dashboard/management/hosts')
        const createHost = await until(
            () => select('main.hosts-page') && findButton('Create', select('main.hosts-page')),
            'Hosts did not load'
        )
        const [firstHost, secondHost] = await until(() => {
            const cards = document.querySelectorAll<HTMLElement>('.host-card')
            return cards.length === 2 && cards
        }, 'Host cards did not load')
        const originalTop = required(firstHost).getBoundingClientRect().top
        required(
            required(firstHost).querySelector<HTMLInputElement>('input[type=checkbox]')
        ).click()
        const selectionPanel = await until(
            () => select('.selection-panel'),
            'Selecting a host did not open the floating actions'
        )
        if (
            getComputedStyle(selectionPanel).position !== 'fixed' ||
            required(firstHost).getBoundingClientRect().top !== originalTop
        ) {
            throw new Error('Selecting a host moved the list')
        }
        getButton('Select all', selectionPanel).click()
        await until(
            () =>
                required(
                    required(secondHost).querySelector<HTMLInputElement>('input[type=checkbox]')
                ).checked,
            'Select all did not include the second host'
        )
        getButton('Clear selection', selectionPanel).click()
        await until(() => !selectionPanel.isConnected, 'Clearing selection did not close actions')

        const grip = required(firstHost).querySelector<HTMLElement>('.grip')
        const handle = required(grip).getBoundingClientRect()
        const firstBox = required(firstHost).getBoundingClientRect()
        const secondBox = required(secondHost).getBoundingClientRect()
        const fromY = handle.top + handle.height / 2
        const toY = fromY + secondBox.top - firstBox.top
        let captured = false
        required(grip).setPointerCapture = () => {
            captured = true
        }
        const pointer = (type: string, clientY: number) =>
            new PointerEvent(type, {
                bubbles: true,
                pointerId: 1,
                isPrimary: true,
                clientX: handle.left + handle.width / 2,
                clientY
            })
        required(grip).dispatchEvent(pointer('pointerdown', fromY))
        if (!captured) throw new Error('The host grip did not capture the pointer')
        required(grip).dispatchEvent(pointer('pointermove', toY))
        await until(
            () =>
                required(firstHost).classList.contains('dragging') &&
                required(secondHost).style.getPropertyValue('--host-offset') === '0px',
            'The cards did not rearrange during the drag'
        )
        window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
        await until(
            () =>
                !required(firstHost).classList.contains('dragging') &&
                required(firstHost).style.getPropertyValue('--host-offset') === '0px',
            'Cancelling the drag did not restore the original order'
        )
        const afterHosts =
            required(required(firstHost).parentElement).getBoundingClientRect().bottom + 16
        required(grip).dispatchEvent(pointer('pointerdown', fromY))
        required(grip).dispatchEvent(pointer('pointermove', afterHosts))
        required(grip).dispatchEvent(pointer('pointerup', afterHosts))
        await until(
            () =>
                select('.host-card') === secondHost &&
                secondHost.querySelector<HTMLElement>('.grip:enabled'),
            'Dropping past the last host card did not persist the order'
        )

        const hostView = findButton('Toggle view mode', select('main.hosts-page'))
        required(hostView).click()
        const hostHeaders = await until(() => {
            const headers = document.querySelectorAll<HTMLButtonElement>(
                '.hosts-page thead th[aria-sort] button'
            )
            return headers.length > 0 && headers
        }, 'Sortable host columns did not load')
        for (const button of hostHeaders) {
            const style = getComputedStyle(button)
            if (style.backgroundColor !== 'rgba(0, 0, 0, 0)' || style.paddingInlineStart !== '0px')
                throw new Error('A host column header used the filled button style')
        }
        const [sortHost] = hostHeaders
        for (const direction of ['ascending', 'descending', 'none']) {
            required(sortHost).click()
            await until(
                () =>
                    required(required(sortHost).closest('th')).getAttribute('aria-sort') ===
                    direction,
                `Host column did not cycle to ${direction}`
            )
        }
        const hostFilter = select<HTMLInputElement>(
            'main.hosts-page input[aria-label="Filter by Remark"]'
        )
        setValue(required(hostFilter), 'Second host')
        await until(
            () =>
                select('main.hosts-page .table-summary [role=status]')?.textContent.trim() ===
                '1 / 2',
            'The inline host filter did not reduce the results'
        )
        getButton('Reset', select('main.hosts-page .table-summary')).click()
        await until(
            () =>
                !required(hostFilter).value &&
                select('main.hosts-page .table-summary [role=status]')?.textContent.trim() ===
                    '2 / 2',
            'The host table reset did not restore the complete results'
        )
        required(hostView).click()
        await until(() => select('.host-card'), 'Host cards did not return')

        createHost.click()
        const hostEditor = await until(
            () => select<HTMLDialogElement>('dialog[open]'),
            'Host editor did not open'
        )
        if (hostEditor.querySelector<HTMLElement>('.option-group:not([hidden])')) {
            throw new Error('A blank host editor displayed empty option groups')
        }
        const addOption = findButton('Add', hostEditor)
        required(addOption).click()
        const hostSearch = await until(
            () => hostEditor.querySelector<HTMLInputElement>('.option-picker [role=combobox]'),
            'Host option search did not open'
        )
        if (document.activeElement !== hostSearch)
            throw new Error('Host option search was not focused')
        hostSearch.value = 'Security Layer'
        hostSearch.dispatchEvent(new Event('input', { bubbles: true }))
        await until(
            () =>
                hostEditor
                    .querySelector<HTMLElement>('.option-picker [role=option]')
                    ?.textContent.includes('Security layer'),
            'Host option search did not filter the options'
        )
        hostSearch.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true }))
        await until(
            () => hostSearch.getAttribute('aria-activedescendant'),
            'No option was highlighted'
        )
        hostSearch.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }))
        await until(() => !hostSearch.isConnected, 'Enter did not select the highlighted option')
        const visibleGroups = [...hostEditor.querySelectorAll<HTMLElement>('.option-group')].filter(
            (group) => getComputedStyle(group).display !== 'none'
        )
        if (
            visibleGroups.length !== 1 ||
            required(visibleGroups[0]).querySelector<HTMLElement>('.option-label')?.textContent !==
                'Security'
        ) {
            throw new Error('Adding an option did not reveal only its group')
        }
        if (document.activeElement !== addOption) throw new Error('Focus did not return to Add')

        async function addHostOption(label: string) {
            required(addOption).click()
            const search = await until(
                () => hostEditor.querySelector<HTMLInputElement>('.option-picker [role=combobox]'),
                'Host option search did not open'
            )
            setValue(search, label)
            const option = await until(
                () =>
                    [
                        ...hostEditor.querySelectorAll<HTMLElement>('.option-picker [role=option]')
                    ].find((item) => item.textContent.trim() === label),
                `Host option ${label} was not available`
            )
            option.click()
            await until(() => !search.isConnected, `Host option ${label} was not added`)
        }

        await addHostOption('Mihomo IP version')
        if (hostEditor.querySelector('select, datalist'))
            throw new Error('The host form still contains a browser-native picker')
        const ipValue = hostEditor.querySelector<HTMLInputElement>(
            'input[type=hidden][name=mihomoIpVersion]'
        )
        const ipControl = required(required(ipValue).parentElement).querySelector<HTMLInputElement>(
            '[role=combobox]'
        )
        required(ipControl).focus()
        required(ipControl).dispatchEvent(new KeyboardEvent('keydown', { key: ' ', bubbles: true }))
        const ipv6 = await until(
            () =>
                [
                    ...hostEditor.querySelectorAll<HTMLElement>(
                        '[popover]:popover-open [role=option]'
                    )
                ].find((item) => item.textContent.trim() === 'ipv6'),
            'Mihomo IP version did not open a panel list'
        )
        ipv6.click()
        await until(
            () => required(ipValue).value === 'ipv6',
            'The chosen IP version did not reach the form'
        )
        getButton('Clear', required(ipValue).parentElement).click()
        await until(
            () => required(ipValue).value === '',
            'Clearing the IP version did not reach the form'
        )

        await addHostOption('Tags')
        const tagControl = hostEditor.querySelector<HTMLElement>('.tags-control [role=combobox]')
        required(tagControl).focus()
        const fixtureTag = await until(
            () =>
                [
                    ...hostEditor.querySelectorAll<HTMLElement>(
                        '[popover]:popover-open [role=option]'
                    )
                ].find((item) => item.textContent.trim() === 'FIXTURE'),
            'Host tag suggestions did not open a panel list'
        )
        fixtureTag.click()
        await until(
            () =>
                required(
                    hostEditor.querySelector<HTMLInputElement>('input[type=hidden][name=tags]')
                ).value === 'FIXTURE',
            'Selecting a suggested tag did not update the host form'
        )

        const openPreview = (editor: HTMLDialogElement) => {
            getButton('Preview', editor).click()
            return until(() => {
                const preview = [
                    ...document.querySelectorAll<HTMLDialogElement>('dialog[open]')
                ].at(-1)
                return preview !== editor && preview
            }, 'Host preview did not open')
        }
        await until(
            () => hostEditor.querySelector<HTMLElement>('.inbound-select:enabled'),
            'Host inbound selector did not load'
        ).then((button) => button.click())
        const picker = await until(
            () => select('dialog[open] .profile-toggle')?.closest('dialog'),
            'Host inbound picker did not open'
        )
        required(picker.querySelector<HTMLElement>('.profile-toggle')).click()
        await until(
            () => picker.querySelector<HTMLInputElement>('li input'),
            'No inbound was available'
        ).then((input) => input.click())
        getButton('Save', picker).click()
        await until(() => !picker.isConnected, 'Host inbound selection did not close')
        setValue(
            required(hostEditor.querySelector<HTMLInputElement>('[name=remark]')),
            'Draft preview host'
        )
        setValue(
            required(hostEditor.querySelector<HTMLInputElement>('[name=address]')),
            'draft.example.test'
        )
        setValue(required(hostEditor.querySelector<HTMLInputElement>('[name=port]')), '8443')
        const draftPreview = await openPreview(hostEditor)
        const draftHeaders = draftPreview.querySelector<HTMLTextAreaElement>(
            'textarea:not([readonly])'
        )
        const draftUserAgent = draftPreview.querySelector<HTMLInputElement>(
            'input[placeholder^=ClashMeta]'
        )
        if (
            Math.abs(
                required(draftUserAgent).getBoundingClientRect().top -
                    required(draftHeaders).getBoundingClientRect().top
            ) > 1
        ) {
            throw new Error('The host preview fields are vertically misaligned')
        }
        const headersHelp = findButton('Which headers should I enter?', draftPreview)
        const headersGuide = document.getElementById(
            required(headersHelp).getAttribute('aria-controls') ?? ''
        )
        setValue(required(draftHeaders), 'X-Preview-Mode: draft:config')
        required(headersHelp).click()
        await until(
            () =>
                !required(headersGuide).hidden &&
                required(headersHelp).getAttribute('aria-expanded') === 'true',
            'The request headers guide did not open'
        )
        if (
            !required(headersGuide).textContent.includes('X-HWID: demo-device-001') ||
            !required(headersGuide).textContent.includes('x-hwid-not-supported: true') ||
            !required(headersGuide).textContent.includes('Accept: text/html') ||
            required(draftHeaders).value !== 'X-Preview-Mode: draft:config'
        ) {
            throw new Error('The request headers guide was incomplete or changed the request')
        }
        required(headersHelp).click()
        await until(() => required(headersGuide).hidden, 'The request headers guide did not close')
        setValue(required(draftHeaders), 'invalid header')
        getButton('Generate preview', draftPreview).click()
        await until(
            () =>
                draftPreview
                    .querySelector<HTMLElement>('[role=alert]')
                    ?.textContent.includes('Name: value'),
            'Malformed request headers did not show a validation error'
        )
        setValue(required(draftHeaders), 'X-Preview-Mode: draft:config')
        required(draftPreview.querySelector<HTMLInputElement>('input[type=checkbox]')).click()
        getButton('Generate preview', draftPreview).click()
        await until(
            () =>
                draftPreview.querySelector<HTMLElement>('.body pre')?.textContent ===
                'draft.example.test:8443',
            'Preview did not send the draft host, selected inbound, and custom header'
        )
        getButton('Close', draftPreview).click()
        await until(
            () => !draftPreview.isConnected && hostEditor.open,
            'Closing the preview did not return to the draft'
        )
        getButton('Close', hostEditor).click()
        expectDialogExit(hostEditor, 'slide')
        await until(() => !hostEditor.isConnected, 'The host editor did not close')

        openPanelRoute(`dashboard/open/host/${hostUuid}`)
        const savedHost = await until(
            () =>
                select<HTMLInputElement>('.host-details[open] input[name=address]')?.closest(
                    'dialog'
                ),
            'Saved host editor did not open'
        )
        required(savedHost.querySelector<HTMLElement>('[aria-label="Delete"]')).click()
        const deleteConfirmation = await until(
            () =>
                [...document.querySelectorAll<HTMLDialogElement>('dialog[open]')].find(
                    (dialog) =>
                        dialog !== savedHost &&
                        dialog.querySelector<HTMLElement>('h2')?.textContent === 'Delete'
                ),
            'Deleting a host did not open the panel confirmation'
        )
        getButton('Cancel', deleteConfirmation).click()
        await until(
            () => !deleteConfirmation.isConnected && savedHost.open,
            'Cancelling deletion did not return to the host editor'
        )
        setValue(
            required(savedHost.querySelector<HTMLInputElement>('input[name=address]')),
            'unsaved.example.test'
        )
        const savedPreview = await openPreview(savedHost)
        setValue(
            required(savedPreview.querySelector<HTMLInputElement>('input:not([type=checkbox])')),
            'v2rayN/7.0.0'
        )
        setValue(
            required(savedPreview.querySelector<HTMLTextAreaElement>('textarea:not([readonly])')),
            'X-Preview-Mode: saved'
        )
        required(savedPreview.querySelector<HTMLInputElement>('input[type=checkbox]')).click()
        getButton('Generate preview', savedPreview).click()
        const previewStatus = await until(() => {
            const error = savedPreview.querySelector<HTMLElement>('[role=alert]')
            if (error) throw new Error(`Saved host preview failed: ${error.textContent}`)
            return savedPreview.querySelector<HTMLElement>('[role=status]')
        }, 'Saved host preview did not return a response')
        if (
            !/HTTP 200\s*·\s*XRAY_JSON/.test(previewStatus.textContent) ||
            !previewStatus.textContent.includes('Matched rule: Saved host rule') ||
            !savedPreview
                .querySelector<HTMLElement>('.headers pre')
                ?.textContent.includes('X-Preview: saved') ||
            savedPreview.querySelector<HTMLElement>('.body pre')?.textContent !==
                '{\n  "address": "saved.example.test:443"\n}'
        ) {
            throw new Error(`Unexpected saved host preview: ${previewStatus.textContent}`)
        }
        setValue(
            required(savedPreview.querySelector<HTMLTextAreaElement>('textarea:not([readonly])')),
            'X-Preview-Mode: drop'
        )
        getButton('Generate preview', savedPreview).click()
        await until(
            () => savedPreview.textContent.includes('Connection closed without a response'),
            'Socket drop did not clear the response and show its status'
        )
        if (savedPreview.querySelector('.headers, .body') || findButton('Copy', savedPreview))
            throw new Error('Socket drop displayed an empty response section')
        getButton('Close', savedPreview).click()
        await until(() => !savedPreview.isConnected, 'Saved preview did not close')
        const sni = savedHost.querySelector<HTMLInputElement>('input[name=sni]')
        if (sni?.value !== 'saved-sni.example.test') throw new Error('Missing saved SNI')
        getButton('Remove', sni.closest<HTMLElement>('.optional-field')).click()
        await until(() => !sni.isConnected, 'The SNI reset did not remove its option')
        getButton('Add', savedHost).click()
        const sniOption = await until(
            () =>
                [...savedHost.querySelectorAll<HTMLElement>('.option-picker [role=option]')].find(
                    (option) => option.textContent.trim() === 'SNI'
                ),
            'The removed SNI option did not return to Add'
        )
        sniOption.click()
        const emptySni = await until(
            () => savedHost.querySelector<HTMLInputElement>('input[name=sni]'),
            'SNI could not be added again'
        )
        if (emptySni.value) throw new Error('Re-adding SNI restored its removed value')
        getButton('Remove', emptySni.closest<HTMLElement>('.optional-field')).click()
        getButton('Save', savedHost).click()
        await until(() => !savedHost.isConnected, 'Saving the SNI reset did not close the editor')
        openPanelRoute(`dashboard/open/host/${hostUuid}`)
        const reopenedHost = await until(
            () =>
                select<HTMLInputElement>('.host-details[open] input[name=address]')?.closest(
                    'dialog'
                ),
            'The host did not reopen after the reset'
        )
        if (reopenedHost.querySelector<HTMLInputElement>('input[name=sni]'))
            throw new Error('SNI was not cleared')
        reopenedHost.dispatchEvent(new Event('cancel', { cancelable: true }))
        expectDialogExit(reopenedHost, 'slide')
        await until(() => !reopenedHost.isConnected, 'The host editor did not close on Escape')

        openPanelRoute(`dashboard/open/internal-squad/${squadUuid}`)
        const directSquad = await until(
            () => select<HTMLDialogElement>('dialog.squad-inbounds[open]'),
            'The generic entity route shadowed the internal squad drawer'
        )
        getButton('Close', directSquad).click()
        await until(() => !directSquad.isConnected, 'The internal squad drawer did not close')

        openPanelRoute('dashboard/subpage/00000000-0000-0000-0000-000000000000')
        const ios = await until(
            () =>
                [...document.querySelectorAll<HTMLElement>('.platform-card')].find(
                    (card) =>
                        card.querySelector<HTMLElement>('summary strong')?.textContent === 'iOS'
                ),
            'The subpage editor did not mount its iOS platform'
        )
        const connectionKeys = [...document.querySelectorAll<HTMLLabelElement>('label.option')]
            .find((label) => label.textContent.includes('Show connection keys'))
            ?.querySelector<HTMLInputElement>('input[type=checkbox]')
        if (!connectionKeys) throw new Error('The connection keys checkbox did not render')
        if (!connectionKeys.checked) connectionKeys.click()
        await until(() => connectionKeys.checked, 'The connection keys checkbox did not toggle')
        if (
            getComputedStyle(connectionKeys, '::before').content !== 'none' ||
            getComputedStyle(connectionKeys, '::after').content === 'none' ||
            getComputedStyle(connectionKeys).backgroundColor === 'rgba(0, 0, 0, 0)'
        )
            throw new Error('The selected option must render a filled checkbox with one mark')
        const platformHeader = ios.querySelector('summary')
        required(platformHeader).click()
        const iconPicker = await until(
            () => ios.querySelector<HTMLButtonElement>('button.choose'),
            'iOS did not expand'
        )
        iconPicker.click()
        const icon = await until(
            () => findButton('TV'),
            'The SVG picker did not show the icon library'
        )
        icon.click()
        await until(
            () => iconPicker.textContent.trim() === 'TV',
            'The platform icon did not update'
        )
        required(ios.querySelector<HTMLButtonElement>('button.localized')).click()
        const translation = await until(
            () => select<HTMLInputElement>('dialog[open] .translations input'),
            'The localized platform name did not open its editor'
        )
        translation.value = 'Edited iOS'
        translation.dispatchEvent(new Event('input', { bubbles: true }))
        getButton('Close', translation.closest('dialog')).click()
        required(platformHeader).click()
        await until(() => !iconPicker.isConnected, 'iOS did not collapse')
        required(platformHeader).click()
        await until(
            () =>
                ios
                    .querySelector<HTMLButtonElement>('button.localized')
                    ?.textContent.includes('Edited iOS'),
            'Collapsing the platform discarded its translation draft'
        )

        getButton('Happ', ios).click()
        const appEditor = await until(
            () => select<HTMLDialogElement>('dialog.app-editor-overlay[open]'),
            'App editor did not open'
        )
        const blockRows = appEditor.querySelectorAll<HTMLElement>('.block-row')
        required(required(blockRows[0]).querySelector<HTMLElement>('.block-edit')).click()
        const blockEditor = await until(
            () => select<HTMLDialogElement>('dialog.modal[open]'),
            'Clicking a block did not open its editor'
        )
        const buttonCount = blockEditor.querySelectorAll<HTMLElement>('.button-card').length
        getButton('Add button', blockEditor).click()
        const addedButton = await until(
            () => blockEditor.querySelectorAll<HTMLElement>('.button-card')[buttonCount],
            'Adding a button did not create a collapsed row'
        )
        const buttonDetails = addedButton.querySelector('details')
        if (required(buttonDetails).open) throw new Error('The new button opened automatically')
        required(required(buttonDetails).querySelector('summary')).click()
        getButton('Template variables', addedButton).click()
        const variableHelp = await until(
            () =>
                [...document.querySelectorAll<HTMLDialogElement>('dialog[open]')].find(
                    (dialog) =>
                        dialog.querySelector<HTMLElement>('h2')?.textContent ===
                        'Template variables'
                ),
            'The button link did not open the template variables'
        )
        if (
            ![...variableHelp.querySelectorAll('code')].some(
                (item) => item.textContent === '{{HAPP_CRYPT3_LINK}}'
            )
        )
            throw new Error('The link helper omitted the subscription page variables')
        getButton('Close', variableHelp).click()
        await until(() => !variableHelp.isConnected, 'Template variables did not close')
        const link = addedButton.querySelector<HTMLInputElement>(
            'input[placeholder="https:// or app://"]'
        )
        required(link).value = 'https://example.test'
        required(link).dispatchEvent(new Event('input', { bubbles: true }))
        required(required(buttonDetails).querySelector('summary')).click()
        required(required(buttonDetails).querySelector('summary')).click()
        if (required(link).value !== 'https://example.test')
            throw new Error('Collapsing discarded the button link')
        getButton('Remove', addedButton).click()
        await until(() => !addedButton.isConnected, 'Removing a button left it in the editor')
        getButton('Close', blockEditor).click()
        await until(() => !blockEditor.isConnected, 'The block editor did not close')
        if (!appEditor.open) throw new Error('Closing a block closed the app editor')
        required(
            required(blockRows[0]).querySelector<HTMLElement>('[aria-label="Move block down"]')
        ).click()
        await until(
            () => appEditor.querySelector<HTMLElement>('.block-row') === blockRows[1],
            'Moving a block did not update the app editor order'
        )
        getButton('Close', appEditor).click()
        await until(() => !appEditor.isConnected, 'The app editor did not close')

        openPanelRoute('dashboard/subpage')
        const leaveSubpage = await until(
            () => findButton('Leave'),
            'The unsaved draft was not guarded'
        )
        leaveSubpage.click()
        const createSubpage = await until(() => findButton('Create'), 'Subpages did not load')
        createSubpage.click()
        const subpageName = await until(
            () =>
                select<HTMLInputElement>(
                    'dialog[open] input[placeholder="My Subscription Page Config"]'
                ),
            'The create form did not open'
        )
        if (document.activeElement !== subpageName) throw new Error('The name was not focused')
        if (!subpageName.required || subpageName.validity.valid)
            throw new Error('The subpage name was not required')
        subpageName.value = 'Smoke subscription'
        subpageName.dispatchEvent(new Event('input', { bubbles: true }))
        getButton('Create', subpageName.closest('dialog')).click()
        await until(
            () =>
                location.pathname ===
                    `${scope}dashboard/subpage/41414141-4141-4141-8141-414141414141` &&
                document.title.includes('Smoke subscription') &&
                !select<HTMLDialogElement>('dialog[open]'),
            'Creating a subpage did not open the new editor'
        )
        getButton('Save', select('.editor-actions')).click()
        const savedSubpage = await until(
            () => select<HTMLInputElement>('dialog[open] .saved-notice input'),
            'Saving a subscription page did not show the restart command'
        )
        if (savedSubpage.value !== 'docker restart gowave-subpage')
            throw new Error('The restart command must target the gowave-subpage container')
        getButton('Close', savedSubpage.closest('dialog')).click()
        await until(() => !savedSubpage.isConnected, 'The restart notice did not close')

        openPanelRoute('dashboard/tools/sessions-explorer')
        const startScan = await until(() => {
            const button = findButton('Start exploring')
            return button && !button.disabled && button
        }, 'The Sessions Explorer did not find the online nodes')
        startScan.click()
        await until(
            () =>
                select('main [role="progressbar"]')?.getAttribute('aria-valuenow') === '0' &&
                select('main li')?.closest('section')?.textContent.includes('GeoCheck node'),
            'The scan did not show progress and active nodes'
        )
        const animationStage = select('main .scan .animation')
        if (
            required(animationStage).querySelector('svg') ||
            !required(animationStage).querySelector('span')
        ) {
            throw new Error('The scan displayed the legacy globe while its animation was loading')
        }
        await until(
            () =>
                required(animationStage).querySelector<HTMLCanvasElement>('canvas.ready') &&
                !required(animationStage).querySelector('span') &&
                performance
                    .getEntriesByType('resource')
                    .some(({ name }) =>
                        /\/dashboard\/lotties\/(duck-progress|globe|jail)\.lottie$/.test(name)
                    ),
            'The scan did not load a bundled progress animation under the panel base path'
        )
        const searchIp = await until(
            () => select<HTMLInputElement>('main input[type="search"]'),
            'The scan did not display results and IP search'
        )
        const explorer = searchIp.closest('main')
        if (
            !findButton('Restart scan', required(explorer).querySelector('header')) ||
            !findButton('Clear results', required(explorer).querySelector('header')) ||
            !required(explorer).querySelector<HTMLAnchorElement>(
                'a[aria-label="IP Info: 192.0.2.11"]'
            ) ||
            !findButton('Copy 192.0.2.11', explorer)
        )
            throw new Error('The session results omitted header actions or IP actions')
        const resultHeader = required(explorer).querySelector<HTMLElement>('article header')
        const copyWrapper = required(explorer).querySelector<HTMLElement>(
            '.ip-copy-wrap .input-wrapper'
        )
        if (
            getComputedStyle(required(resultHeader)).borderBlockEndWidth !== '0px' ||
            getComputedStyle(required(copyWrapper), '::after').content !== 'none'
        ) {
            throw new Error('The session cards still have the dividers or IP field overlay')
        }
        setValue(searchIp, '192.0.2.12')
        await until(
            () =>
                findButton('Copy 192.0.2.12', explorer) && !findButton('Copy 192.0.2.11', explorer),
            'IP search did not narrow the user cards'
        )
        getButton('Clear results', explorer).click()
        await until(() => findButton('Start exploring'), 'Clearing results did not reset the scan')

        async function viewport(width: number, height: number) {
            document.body.dataset['viewport'] = JSON.stringify({ width, height })
            await until(() => innerWidth === width, `The browser did not resize to ${width}px`)
        }

        function assertFits(element: Element, label: string) {
            const bounds = element.getBoundingClientRect()
            if (!bounds.width || bounds.left < -1 || bounds.right > innerWidth + 1) {
                throw new Error(`${label} extends beyond the ${innerWidth}px viewport`)
            }
        }

        await viewport(320, 640)
        openPanelRoute('dashboard/management/users')
        const mobileUser = await until(
            () => select<HTMLAnchorElement>('.mobile-user-list a'),
            'Users did not open in the compact list'
        )
        const mobilePalette = await openPalette(true)
        const originalFill = rootColor('--mantine-primary-color-filled')
        setValue(get<HTMLInputElement>('.palette-editor .accent input[type=color]'), '#fce214')
        await until(
            () => rootColor('--mantine-primary-color-filled') === '#fce214',
            'The mobile color picker did not preview the chosen color'
        )
        if (mobilePalette.scrollWidth > mobilePalette.clientWidth)
            throw new Error('The palette editor overflowed the mobile viewport')
        mobilePalette.requestClose()
        await until(
            () =>
                !mobilePalette.isConnected &&
                rootColor('--mantine-primary-color-filled') === originalFill,
            'Dismissing the mobile palette kept unsaved colors'
        )
        const shellMenu = getButton('More actions', select('.dashboard-header'))
        assertFits(shellMenu, 'Dashboard menu')
        shellMenu.click()
        const enableSnowfall = await until(
            () => findButton('Turn on snowfall', select('[role=menu][aria-label="More actions"]')),
            'Mobile menu did not reflect the desktop snowfall preference'
        )
        enableSnowfall.click()
        await until(
            () => shellMenu.getAttribute('aria-expanded') === 'false',
            'The mobile menu did not close after enabling snowfall'
        )
        if (localStorage.getItem('gowave-snowfall') !== 'true') {
            throw new Error('The mobile control did not save the snowfall preference')
        }
        if (reducedSnowMotion) {
            if (select('.snowfall')) throw new Error('Mobile snowfall ignored reduced motion')
        } else {
            const snowfall = await until(
                () => select('.snowfall'),
                'Mobile snowfall did not appear'
            )
            if (!snowfall.childElementCount || snowfall.childElementCount >= desktopFlakeCount) {
                throw new Error('Mobile snowfall did not reduce the flake count')
            }
            await expectSnowAcrossViewport(snowfall)
        }
        shellMenu.click()
        const disableSnowfall = await until(
            () => findButton('Turn off snowfall', select('[role=menu][aria-label="More actions"]')),
            'Mobile menu did not offer to turn off snowfall'
        )
        disableSnowfall.click()
        await until(() => !select('.snowfall'), 'The mobile control did not turn off snowfall')
        if (localStorage.getItem('gowave-snowfall') !== 'false') {
            throw new Error('The mobile control did not remember that snowfall was turned off')
        }
        const mobileNav = findButton('Navigation', select('.dashboard-header'))
        required(mobileNav).click()
        const firstNavIcon = await until(
            () => select('.dashboard-sidebar.nav-open .sidebar-icon :is(svg, img)'),
            'The compact navigation did not open'
        )
        if (Number.parseFloat(getComputedStyle(firstNavIcon).width) > 16) {
            throw new Error('The compact navigation used a large icon')
        }
        getButton('Close navigation', select('.dashboard-sidebar')).click()
        assertFits(mobileUser, 'User row')
        const summary = await until(
            () =>
                select('.mobile-user-summary dd strong')?.textContent.trim() === '2' &&
                select('.mobile-user-summary'),
            'The mobile users summary did not load the fixture counts'
        )
        assertFits(summary, 'User summary')
        const summaryRows = () =>
            new Set(
                [...summary.querySelectorAll<HTMLElement>(':scope > *')].map(
                    (cell) => cell.offsetTop
                )
            ).size
        await until(
            () => summary.querySelectorAll('dd').length === 5 && summaryRows() === 2,
            'The phone did not group all five user counters in two rows'
        )

        await viewport(580, 800)
        await until(() => summaryRows() === 1, 'The five counters did not fit on one line')
        const statusBadge = mobileUser.querySelector<HTMLElement>('.user-status')
        const compactPagination = select('.users-panel .pagination')
        if (
            required(statusBadge).getBoundingClientRect().width > 100 ||
            required(compactPagination).querySelector<HTMLElement>('.page-size > span')
        ) {
            throw new Error('The compact user layout lost its proportions at a wider viewport')
        }
        await viewport(320, 640)
        if (
            Number.parseFloat(
                getComputedStyle(
                    required(mobileUser.querySelector<HTMLElement>('.mobile-user-expiry'))
                ).fontSize
            ) < 13
        ) {
            throw new Error('The mobile user list used undersized details')
        }
        if (
            select<HTMLDialogElement>('dialog[open]') ||
            mobileUser.getBoundingClientRect().bottom > innerHeight
        ) {
            throw new Error('A mobile user is not visible on entry')
        }
        required(shellMenu).click()
        await until(
            () => select('.action-menu:popover-open [role=menuitem]'),
            'Dashboard menu did not open'
        )
        const signOut = [
            ...document.querySelectorAll<HTMLElement>('.action-menu [role=menuitem]')
        ].find((item) => item.textContent.trim() === 'Sign out')
        if (!signOut) throw new Error('Dashboard menu omitted sign out')
        assertFits(signOut, 'Sign out')
        required(shellMenu).click()
        getButton('Filters', select('.users-panel')).click()
        await until(() => select('dialog[open] .mobile-filter-list'), 'Mobile filters did not open')
        getButton('Close', select<HTMLDialogElement>('dialog[open]')).click()
        await until(
            () => !select<HTMLDialogElement>('dialog[open]'),
            'Mobile filters did not close'
        )
        mobileUser.click()
        const editorSave = await until(
            () => select<HTMLButtonElement>('dialog[open] .user-footer button[type=submit]'),
            'The mobile user editor did not open'
        )
        assertFits(editorSave, 'Save user')
        const userEditor = required(editorSave.closest('dialog'))
        if (userEditor.scrollWidth > userEditor.clientWidth)
            throw new Error('The mobile user form extends past the dialog edge')
        userEditor.scrollTop = userEditor.scrollHeight
        const saveBox = editorSave.getBoundingClientRect()
        if (
            !editorSave.contains(
                document.elementFromPoint(
                    saveBox.x + saveBox.width / 2,
                    saveBox.y + saveBox.height / 2
                )
            )
        )
            throw new Error('The user form obscured the save action after scrolling')
        const saveLabel = editorSave.querySelector<HTMLElement>('.mantine-Button-label')
        if (required(saveLabel).scrollWidth > required(saveLabel).clientWidth + 1) {
            throw new Error('The mobile editor clipped the save label')
        }
        getButton('Close', editorSave.closest('dialog')).click()
        await until(
            () => !select<HTMLDialogElement>('dialog[open]'),
            'The mobile user editor did not close'
        )
        const mobileUserMenu = findButton('More actions', select('.users-panel'))
        required(mobileUserMenu).click()
        await until(
            () => findButton('Full table', select('.users-panel')),
            'Full table is unavailable'
        )
        getButton('Full table', select('.users-panel')).click()
        await until(() => select('.users-panel table'), 'The full users table did not render')

        await viewport(390, 844)
        openPanelRoute('dashboard/management/nodes')
        const mobileNode = await until(() => select('.node-item'), 'The mobile nodes did not load')
        const mobileMetric = select('.nodes-page .metric-card')
        if (
            Number.parseFloat(
                getComputedStyle(
                    required(required(mobileMetric).querySelector<HTMLElement>('.metric-value'))
                ).fontSize
            ) > 16 ||
            getComputedStyle(
                required(required(mobileMetric).querySelector<HTMLElement>('.mobile-label'))
            ).whiteSpace !== 'normal'
        ) {
            throw new Error('The mobile summary did not keep numbers and labels in proportion')
        }
        const nodeHeader = select('.nodes-page .page-header')
        const nodeBadge = required(nodeHeader).querySelector<HTMLElement>('.theme-icon')
        const nodeCreate = findButton('Create', nodeHeader)
        if (
            required(nodeBadge).getBoundingClientRect().width > 24 ||
            required(required(nodeBadge).querySelector('svg')).getBoundingClientRect().width > 16 ||
            required(required(nodeCreate).querySelector('svg')).getBoundingClientRect().width >
                16 ||
            Number.parseFloat(getComputedStyle(required(nodeCreate), '::before').width) > 28 ||
            required(nodeCreate).getBoundingClientRect().width < 44
        ) {
            throw new Error(
                'The mobile node header did not separate compact icons from touch targets'
            )
        }
        required(mobileNode.querySelector<HTMLElement>('.handle')).click()
        const mobileNodeCheckbox = await until(
            () => mobileNode.querySelector<HTMLInputElement>('input[type=checkbox]'),
            'The mobile node menu did not open'
        )
        mobileNodeCheckbox.click()
        const selection = await until(
            () => select('.nodes-page .selection-toolbar'),
            'Selecting a node did not open the compact actions'
        )
        getButton('Bulk actions', selection).click()
        await until(() => findButton('Bulk edit', selection), 'Bulk edit was missing on mobile')
        if (
            selection.getBoundingClientRect().height > 56 ||
            mobileNode.getBoundingClientRect().top >= innerHeight
        ) {
            throw new Error('The mobile selection actions pushed the nodes out of view')
        }
        getButton('Bulk actions', selection).click()
        getButton('Clear selection', selection).click()

        openPanelRoute('dashboard/management/hosts')
        await until(() => select('.hosts-page .scroll'), 'The mobile hosts did not load')
        if (!select('.host-card')) {
            getButton('More actions', select('.hosts-page')).click()
            await until(() => findButton('View', select('.hosts-page')), 'Host view is unavailable')
            getButton('View', select('.hosts-page')).click()
        }
        const mobileHost = await until(
            () => select('.host-card'),
            'The mobile host cards did not load'
        )
        assertFits(mobileHost, 'Host card')
        required(mobileHost.querySelector<HTMLInputElement>('input[type=checkbox]')).click()
        const hostSelection = await until(
            () => select('.mobile-host-selection .selection-toolbar'),
            'Selecting a host did not open the compact actions'
        )
        assertFits(hostSelection, 'Host selection actions')
        getButton('Clear selection', hostSelection).click()

        openPanelRoute('dashboard/management/subscription-settings')
        const sectionPicker = await until(
            () => select('main .section-picker [role=combobox]'),
            'Subscription sections did not render the mobile picker'
        )
        assertFits(sectionPicker, 'Subscription section picker')
        sectionPicker.click()
        const remarksOption = await until(
            () =>
                document
                    .getElementById(sectionPicker.getAttribute('aria-controls') ?? '')
                    ?.querySelectorAll<HTMLElement>('[role=option]')[1],
            'The mobile picker did not offer subscription sections'
        )
        remarksOption.click()
        await until(
            () => select('main [role=tabpanel]:not([hidden])')?.id.endsWith('-remarks'),
            'The mobile picker did not switch sections'
        )

        await viewport(430, 932)
        assertFits(sectionPicker, 'Large phone section picker')

        openPanelRoute('dashboard/crm/infra-billing')
        const billingTab = await until(
            () =>
                select<HTMLElement>(
                    'main [role=tab][aria-selected=true][aria-controls=billing-panel-nodes]'
                ),
            'The mobile billing tabs did not load'
        )
        billingTab.focus()
        billingTab.dispatchEvent(new KeyboardEvent('keydown', { key: 'End', bubbles: true }))
        await until(() => {
            const tab = select<HTMLElement>('main [role=tab][aria-selected=true]')
            const panel = tab && panelFor(tab)
            return (
                tab === document.activeElement &&
                panel &&
                !panel.hidden &&
                panel.getAttribute('aria-labelledby') === tab.id &&
                panel.textContent.includes('Fixture Hosting') &&
                document.querySelectorAll('main [role=tabpanel]:not([hidden])').length === 1
            )
        }, 'Mobile billing did not switch to the providers panel')

        openPanelRoute('dashboard/tools/srh-inspector')
        await until(() => {
            const chart = select('.hourly-chart .highcharts-container')
            return (
                chart?.querySelector<HTMLElement>('.highcharts-root')?.getAttribute('height') ===
                    '192' && chart.getBoundingClientRect().height <= 200
            )
        }, 'The mobile history chart did not render at its compact height')
        const historyNotice = select<HTMLButtonElement>('dialog[open] .modal-copy button')
        historyNotice?.click()
        await until(
            () => !select<HTMLDialogElement>('dialog[open]'),
            'The request history notice did not close'
        )

        await viewport(768, 1024)
        assertFits(getButton('More actions', select('.dashboard-header')), 'Tablet menu')
        await viewport(1440, 900)
        await until(
            () => findButton('Sign out', select('header')),
            'Desktop controls did not return'
        )

        getButton('Sign out', select('header')).click()
        await until(
            () => location.pathname === `${scope}auth/login`,
            'Sign out lost the panel base path'
        )
        if (readStorage<{ token?: string }>('sessionStore')?.state?.token !== '') {
            throw new Error('Sign out did not clear the session')
        }
        await until(
            () =>
                select<HTMLInputElement>('main input[name=username]') &&
                select<HTMLInputElement>('main input[name=password]'),
            'Login did not display credential fields'
        )

        const username = select<HTMLInputElement>('main input[name=username]')
        const password = select<HTMLInputElement>('main input[name=password]')
        required(username).value = 'admin'
        required(password).value = 'wrong-password'
        for (const input of [username, password]) {
            required(input).dispatchEvent(new Event('input', { bubbles: true }))
        }
        getButton('Sign in', select('main')).click()
        await until(
            () => select('[role=alert] strong')?.textContent === 'Login',
            'Login failure did not raise a notification'
        )
        openPanelRoute('auth/')
        await until(
            () => location.pathname === `${scope}auth/login`,
            'The auth index did not redirect'
        )
        for (const [query, message] of [
            ['', 'The sign-in response is incomplete'],
            ['?error=access_denied&error_description=Sign-in+cancelled', 'Sign-in cancelled']
        ]) {
            openPanelRoute(`oauth2/callback/github${query}`)
            await until(
                () =>
                    location.pathname === `${scope}auth/login` &&
                    [...document.querySelectorAll<HTMLElement>('[role=alert]')].some((alert) =>
                        alert.textContent.includes(required(message))
                    ),
                'The failed OAuth callback did not return to login and explain the failure'
            )
        }
        openPanelRoute('oauth2/callback/generic?code=00123&state=00042')
        await until(
            () =>
                [...document.querySelectorAll<HTMLElement>('[role=alert]')].some((alert) =>
                    alert.textContent.includes('Opaque callback verified')
                ),
            'The callback did not submit the original code and state'
        )

        document.body.dataset['result'] = 'passed'
    } catch (error) {
        document.body.dataset['result'] = 'failed'
        const message = document.createElement('pre')
        const detail = error instanceof Error ? (error.stack ?? error.message) : String(error)
        const controls = [...document.querySelectorAll<HTMLButtonElement>('main button')].map(
            (button) => `${button.textContent.trim()}${button.disabled ? ' (disabled)' : ''}`
        )
        message.textContent = `${detail} | ${controls.join(', ')} | ${select('main [role=alert]')?.textContent ?? ''} | ${location.pathname} | ${browserErrors.join(' | ')}`
        document.body.replaceChildren(message)
    }
}

// Serialized into the HTML to seed storage before the app mounts.
function seedBrowserStorage(sessionToken: string) {
    if (sessionStorage.getItem('fixture-seeded')) return
    sessionStorage.setItem('fixture-seeded', '1')
    localStorage.setItem('i18nextLng', 'en')
    localStorage.setItem(
        'sessionStore',
        JSON.stringify({ version: 0, state: { token: sessionToken } })
    )
    localStorage.setItem(
        'viewPreferencesStore',
        JSON.stringify({
            version: 2,
            state: {
                experimental: { sshTerminal: true, nodeIntegrations: true, quickLauncher: true },
                quickLinks: [],
                launcherColumns: 3,
                launcherPosition: null
            }
        })
    )
}

function readBody<T>(request: Request): Promise<T> {
    return request.json() as Promise<T>
}

type ReorderItem = { uuid: string; viewPosition: number }
type TagsPatch = { uuid: string; tags: string[] }

export function startSvelteFixture(output: string) {
    const defaultSubpageConfig: unknown = JSON.parse(
        readFileSync(
            new URL('../../backend/internal/database/default_subpage_config.json', import.meta.url),
            'utf8'
        )
    )
    const defaultSubpage = {
        uuid: '00000000-0000-0000-0000-000000000000',
        name: 'Default',
        viewPosition: 0,
        tags: [],
        config: defaultSubpageConfig
    }
    let createdSubpage: typeof defaultSubpage | undefined
    let createdTemplate:
        | {
              uuid: string
              viewPosition: number
              name: string
              tags: string[]
              templateType: string
              templateJson: null
              encodedTemplateYaml: null
          }
        | undefined
    const entry = readFileSync(join(output, 'index.html'), 'utf8')
        .replace(/<base[^>]*data-gowave-base[^>]*>/, `<base href="${panel}" data-gowave-base>`)
        .replace(
            '</head>',
            `<script>(${seedBrowserStorage.toString()})(${JSON.stringify(token)});</script></head>`
        )
        .replace('</body>', `<script type="module" src="${panel}__verify.js"></script></body>`)
    let membersCount = 2
    let nextBillingDate = '2025-05-02T00:00:00Z'
    let tags: string[] = []
    const userDate = '2026-05-01T11:00:00Z'
    const fixtureUser = (id: number) => ({
        id,
        shortUuid: `user-${id}`,
        username: `fixture-${id}`,
        status: 'ACTIVE',
        trafficLimitBytes: id === 43 ? 1024 : 0,
        trafficLimitStrategy: 'NO_RESET',
        expireAt: userDate,
        telegramId: null,
        email: null,
        description: id === 43 ? 'Original description' : null,
        tag: id === 43 ? 'ORIGINAL' : null,
        hwidDeviceLimit: null,
        externalSquadUuid: null,
        trojanPassword: 'fixture',
        vlessUuid: `44444444-4444-4444-8444-4444444444${id}`,
        ssPassword: 'fixture',
        lastTriggeredThreshold: 0,
        subRevokedAt: null,
        lastTrafficResetAt: null,
        createdAt: userDate,
        updatedAt: userDate,
        subscriptionUrl: `https://example.test/api/sub/user-${id}`,
        activeInternalSquads: [],
        userTraffic: {
            usedTrafficBytes: 0,
            lifetimeUsedTrafficBytes: 0,
            onlineAt: null,
            firstConnectedAt: null,
            lastConnectedNodeUuid: null
        }
    })
    const users: [ReturnType<typeof fixtureUser>, ReturnType<typeof fixtureUser>] = [
        fixtureUser(42),
        fixtureUser(43)
    ]
    type ProfileInbound = {
        uuid: string
        profileUuid: string
        tag: string
        type: string
        network: string
        security: string | null
        port: number
        rawInbound: { tag: string; protocol: string }
        activeSquads: string[]
    }
    const hasChecker = existsSync(join(output, 'assets/checker_bg.wasm'))
    let failChecker = hasChecker
    const fixtureProfile = (name: string, viewPosition: number) => ({
        uuid: `44444444-4444-4444-8444-44444444444${viewPosition}`,
        name,
        viewPosition,
        tags: [] as string[],
        config: { LoG: { logLevel: 42 } } as Record<string, unknown>,
        inbounds: [] as ProfileInbound[],
        nodes: [] as { uuid: string; name: string; countryCode: string }[],
        createdAt: '2025-05-01T11:00:00Z',
        updatedAt: '2025-05-01T11:00:00Z'
    })
    const profiles: [ReturnType<typeof fixtureProfile>, ReturnType<typeof fixtureProfile>] = [
        fixtureProfile('First profile', 0),
        fixtureProfile('Second profile', 1)
    ]
    const snippetName = 'Demo snippet'
    const fragments = [{ name: snippetName, snippet: [{ log: { loglevel: 'debug' } }] }]
    const profileList = () => result({ total: profiles.length, configProfiles: profiles })
    const nodeSystem = {
        info: {
            arch: 'amd64',
            cpus: 16,
            cpuModel: 'AMD Ryzen 9 7950X 16-Core Processor',
            memoryTotal: 2 ** 31,
            hostname: 'fixture-node',
            platform: 'Debian GNU/Linux 12 (bookworm)',
            release: '6.1.0-45-amd64',
            type: 'Linux',
            version: '12',
            networkInterfaces: ['lo', 'ens3', 'docker0', 'wg0', 'veth0']
        },
        stats: {
            memoryUsed: Math.round(2 ** 31 * 0.92),
            memoryFree: Math.round(2 ** 31 * 0.08),
            uptime: 10_120_000,
            loadAvg: [0.21, 0.21, 0.09],
            interface: {
                interface: 'ens3',
                rxBytesPerSec: 1_500_000,
                txBytesPerSec: 1_000_000,
                rxTotal: 3_000_000_000_000,
                txTotal: 2_000_000_000_000
            }
        }
    }
    const geoNode = {
        uuid: '55555555-5555-4555-8555-555555555555',
        id: 1,
        name: 'GeoCheck node',
        address: '192.0.2.10',
        port: 2222,
        proxyUrl: null,
        isConnected: true,
        isDisabled: false,
        isConnecting: false,
        lastStatusChange: null,
        lastStatusMessage: null,
        isTrafficTrackingActive: false,
        trafficResetDay: null,
        trafficLimitBytes: null,
        trafficUsedBytes: null,
        notifyPercent: null,
        viewPosition: 0,
        countryCode: 'US',
        consumptionMultiplier: 1,
        nodeConsumptionMultiplier: 1,
        tags: [],
        integrationUuids: [],
        ips: [],
        createdAt: '2025-05-01T11:00:00Z',
        updatedAt: '2025-05-01T11:00:00Z',
        configProfile: { activeConfigProfileUuid: null, activeInbounds: [] },
        providerUuid: null,
        provider: null,
        activePluginUuid: null,
        system: null,
        versions: { node: '1.0.0 (Go)', xray: '26.0.0', coreSource: 'local' },
        xrayUptime: 0,
        usersOnline: 0,
        note: null
    }
    const panelNode = {
        ...geoNode,
        uuid: '55555555-5555-4555-8555-555555555556',
        id: 2,
        name: 'Panel core node',
        viewPosition: 1,
        versions: { ...geoNode.versions, coreSource: 'panel' }
    }
    const legacyNode = {
        ...geoNode,
        uuid: '55555555-5555-4555-8555-555555555557',
        id: 3,
        name: 'Legacy node',
        viewPosition: 2,
        versions: { node: '1.0.0 (Go)', xray: '26.0.0' }
    }
    const nodes = [geoNode, panelNode, legacyNode]
    const previouslyRejectedNodes = Array.from({ length: 24 }, (_, index) => ({
        ...panelNode,
        uuid: `99999999-9999-4999-8999-${String(index + 1).padStart(12, '0')}`,
        id: index + 10,
        name: `Rejected node ${index + 1}`,
        configProfile: { ...panelNode.configProfile, activeConfigProfileUuid: profiles[0].uuid },
        lastStatusMessage: 'Previous config rejected'
    }))
    let configSaveAttempts = 0
    let applyPolls = 0
    let configSavedAt: string | undefined
    const restartModes: boolean[] = []
    const setupNode = {
        ...geoNode,
        uuid: '55555555-5555-4555-8555-555555555558',
        id: 4,
        name: 'Animation test node',
        address: '192.0.2.40',
        isConnected: false,
        isConnecting: true
    }
    let setupPolls = 0
    const inbound = {
        uuid: '66666666-6666-4666-8666-666666666666',
        profileUuid: profiles[1].uuid,
        tag: 'fixture-inbound',
        type: 'vless',
        network: 'tcp',
        security: null,
        port: 443,
        rawInbound: { tag: 'fixture-inbound', protocol: 'vless' },
        activeSquads: [squadUuid]
    }
    profiles[1].inbounds = [inbound]
    const extraInbound = {
        ...inbound,
        uuid: '66666666-6666-4666-8666-666666666667',
        profileUuid: profiles[0].uuid,
        tag: 'extra-inbound',
        rawInbound: { tag: 'extra-inbound', protocol: 'vless' },
        activeSquads: []
    }
    profiles[0].inbounds = [extraInbound]
    const savedHost = {
        uuid: hostUuid,
        remark: 'Saved preview host',
        address: 'saved.example.test',
        port: 443,
        viewPosition: 0,
        isDisabled: true,
        path: null,
        sni: 'saved-sni.example.test',
        host: null,
        alpn: null,
        fingerprint: null,
        xhttpExtraParams: null,
        muxParams: null,
        sockoptParams: null,
        finalMask: null,
        inbound: { configProfileUuid: inbound.profileUuid, configProfileInboundUuid: inbound.uuid },
        serverDescription: null,
        vlessRouteId: null,
        pinnedPeerCertSha256: null,
        verifyPeerCertByName: null,
        shuffleHost: false,
        mihomoX25519: false,
        mihomoIpVersion: null,
        nodes: [],
        xrayJsonTemplateUuid: null,
        excludeFromSubscriptionTypes: [],
        mapper: {},
        includeInSrrRules: [],
        tags: ['FIXTURE'],
        internalSquads: { mode: 'EXCLUDE', squads: [] }
    }
    const secondHost = {
        ...savedHost,
        uuid: '55555555-5555-4555-8555-555555555555',
        remark: 'Second host',
        viewPosition: 1,
        tags: []
    }
    let hosts = [savedHost, secondHost]
    let squadInbounds = [inbound]
    const savedSquad = () => ({
        uuid: squadUuid,
        viewPosition: 0,
        name: 'Demo squad',
        tags,
        info: { membersCount, inboundsCount: squadInbounds.length },
        inbounds: squadInbounds,
        createdAt: userDate,
        updatedAt: userDate
    })
    profiles[1].nodes = [
        { uuid: geoNode.uuid, name: geoNode.name, countryCode: geoNode.countryCode }
    ]
    let externalSquad = {
        uuid: externalUuid,
        name: 'Fixture external squad',
        viewPosition: 0,
        tags: [],
        info: { membersCount: 2 },
        templates: [{ templateType: 'XRAY_BASE64', templateUuid: base64Uuid }],
        subscriptionSettings: null as { randomizeHosts?: boolean } | null,
        hostOverrides: null,
        responseHeadersAdd: {},
        responseHeadersRemove: [],
        hwidSettings: null,
        customRemarks: null,
        subpageConfigUuid: null,
        createdAt: userDate,
        updatedAt: userDate
    }
    let geoPolls = 0
    let homeStatsRequests = 0
    let savedUserEdits = 0
    const requestedUsers = new Set()
    const server = Bun.serve({
        hostname: '127.0.0.1',
        port: 0,
        async fetch(request) {
            const { pathname, searchParams } = new URL(request.url)
            if (pathname === '/fixture/restart-modes') return Response.json(restartModes)
            if (pathname === '/api/auth/login' && request.method === 'POST')
                return Response.json({ message: 'Forbidden' }, { status: 403 })
            if (pathname === '/api/auth/oauth2/callback' && request.method === 'POST') {
                const { provider, code, state } = await readBody<{
                    provider: string
                    code: string
                    state: string
                }>(request)
                const valid = provider === 'generic' && code === '00123' && state === '00042'
                return Response.json(
                    { message: valid ? 'Opaque callback verified' : 'Incorrect callback values' },
                    { status: 403 }
                )
            }
            if (pathname === '/api/auth/status') {
                return result({
                    isLoginAllowed: true,
                    isRegisterAllowed: false,
                    authentication: {
                        password: { enabled: true },
                        passkey: { enabled: false },
                        oauth2: {
                            providers: {
                                github: false,
                                pocketid: false,
                                yandex: false,
                                keycloak: false,
                                generic: false,
                                telegram: false
                            }
                        }
                    },
                    branding: { title: null, logoUrl: null }
                })
            }
            if (pathname.startsWith('/api/')) {
                if (request.headers.get('Authorization') !== `Bearer ${token}`)
                    return new Response(null, { status: 401 })
                if (pathname.replace(/\/$/, '') === '/api/hosts' && request.method === 'PATCH') {
                    const patch = await readBody<
                        Partial<Omit<typeof savedHost, 'sni'>> & { sni?: string | null }
                    >(request)
                    if (
                        patch.uuid !== hostUuid ||
                        patch.sni !== null ||
                        patch.address !== 'unsaved.example.test'
                    )
                        return Response.json({ message: 'Invalid host reset' }, { status: 400 })
                    return result(Object.assign(savedHost, patch))
                }
                if (pathname === '/api/hosts/' && request.method === 'GET') return result(hosts)
                if (pathname === '/api/hosts/actions/reorder' && request.method === 'POST') {
                    const { hosts: order } = await readBody<{ hosts: ReorderItem[] }>(request)
                    if (
                        order.length !== 2 ||
                        order[0]?.uuid !== secondHost.uuid ||
                        order[0].viewPosition !== 1 ||
                        order[1]?.uuid !== hostUuid ||
                        order[1].viewPosition !== 2
                    )
                        return new Response(null, { status: 400 })
                    hosts = [secondHost, savedHost]
                    return result({ isUpdated: true })
                }
                if (pathname === `/api/hosts/${hostUuid}`) return result(savedHost)
                if (pathname === '/api/hosts/tags') return result({ tags: ['FIXTURE'] })
                if (pathname === '/api/hosts/preview' && request.method === 'POST') {
                    const {
                        host,
                        hostUuid: savedUuid,
                        userAgent,
                        requestHeaders,
                        previewAsEnabled
                    } = await readBody<{
                        host?: Pick<
                            typeof savedHost,
                            'remark' | 'address' | 'port' | 'isDisabled' | 'inbound'
                        > | null
                        hostUuid?: string | null
                        userAgent: string
                        requestHeaders: { name: string; value: string }[]
                        previewAsEnabled: boolean
                    }>(request)
                    const mode = requestHeaders[0]?.value
                    const badRequest = () =>
                        Response.json({ message: 'Invalid preview input' }, { status: 400 })
                    if (
                        requestHeaders.length !== 1 ||
                        requestHeaders[0]?.name !== 'X-Preview-Mode' ||
                        !previewAsEnabled
                    )
                        return badRequest()
                    if (mode === 'draft:config') {
                        if (
                            savedUuid ||
                            userAgent !== 'ClashMeta' ||
                            host?.remark !== 'Draft preview host' ||
                            host.address !== 'draft.example.test' ||
                            host.port !== 8443 ||
                            !host.isDisabled ||
                            !profiles.some(
                                (profile) =>
                                    profile.uuid === host.inbound.configProfileUuid &&
                                    profile.inbounds.some(
                                        (item) =>
                                            item.uuid === host.inbound.configProfileInboundUuid
                                    )
                            )
                        )
                            return badRequest()
                        return result({
                            clientType: 'MIHOMO',
                            contentType: 'text/plain',
                            ruleName: 'Draft host rule',
                            status: 200,
                            headers: {},
                            previewContent: `${host.address}:${host.port}`
                        })
                    }
                    if (host || savedUuid !== hostUuid || userAgent !== 'v2rayN/7.0.0')
                        return badRequest()
                    if (mode === 'drop')
                        return result({
                            clientType: 'SOCKET_DROP',
                            contentType: '',
                            ruleName: 'Socket drop rule',
                            status: null,
                            headers: {},
                            previewContent: ''
                        })
                    if (mode !== 'saved') return badRequest()
                    return result({
                        clientType: 'XRAY_JSON',
                        contentType: 'application/json',
                        ruleName: 'Saved host rule',
                        status: 200,
                        headers: { 'X-Preview': mode },
                        previewContent: JSON.stringify({
                            address: `${savedHost.address}:${savedHost.port}`
                        })
                    })
                }
                if (pathname === '/api/subscription-page-configs/') {
                    if (request.method === 'PATCH' && createdSubpage) {
                        const { uuid, config } = await readBody<typeof defaultSubpage>(request)
                        if (uuid === createdSubpage.uuid) {
                            createdSubpage = { ...createdSubpage, config }
                            return result(createdSubpage)
                        }
                    }
                    if (request.method === 'POST') {
                        const { name } = await readBody<{ name: string }>(request)
                        createdSubpage = {
                            ...defaultSubpage,
                            name,
                            uuid: '41414141-4141-4141-8141-414141414141',
                            viewPosition: 1
                        }
                        return result(createdSubpage)
                    }
                    const configs = createdSubpage
                        ? [defaultSubpage, createdSubpage]
                        : [defaultSubpage]
                    return result({ total: configs.length, configs })
                }
                if (pathname === `/api/subscription-page-configs/${defaultSubpage.uuid}`)
                    return result(defaultSubpage)
                if (
                    createdSubpage &&
                    pathname === `/api/subscription-page-configs/${createdSubpage.uuid}`
                )
                    return result(createdSubpage)
                if (pathname === '/api/system/nodes/metrics') {
                    return result({
                        nodes: [
                            {
                                nodeUuid: geoNode.uuid,
                                nodeName: geoNode.name,
                                countryEmoji: '🇺🇸',
                                providerName: 'Fixture Hosting',
                                usersOnline: 3,
                                inboundsStats: [
                                    {
                                        tag: 'active-inbound',
                                        upload: '12.5 MiB',
                                        download: '32 KiB'
                                    },
                                    { tag: 'idle-inbound', upload: '0', download: '0' }
                                ],
                                outboundsStats: [{ tag: 'direct', upload: '0', download: '4 KiB' }]
                            },
                            {
                                nodeUuid: panelNode.uuid,
                                nodeName: panelNode.name,
                                countryEmoji: '🇺🇸',
                                providerName: 'unknown',
                                usersOnline: 0,
                                inboundsStats: [],
                                outboundsStats: []
                            },
                            {
                                nodeUuid: legacyNode.uuid,
                                nodeName: legacyNode.name,
                                countryEmoji: '🇺🇸',
                                providerName: 'unknown',
                                usersOnline: 0,
                                inboundsStats: [],
                                outboundsStats: [{ tag: 'direct', upload: '0', download: '2 KiB' }]
                            }
                        ]
                    })
                }
                if (pathname === '/api/system/stats') {
                    if (++homeStatsRequests === 2)
                        return Response.json({ message: 'Temporary failure' }, { status: 500 })
                    return result({
                        cpu: { cores: 2 },
                        memory: { total: 1024, free: 512, used: 512 },
                        uptime: 100,
                        timestamp: 1,
                        users: {
                            totalUsers: 2,
                            statusCounts: { ACTIVE: 2, DISABLED: 0, EXPIRED: 0, LIMITED: 0 }
                        },
                        onlineStats: { lastDay: 2, lastWeek: 2, neverOnline: 0, onlineNow: 1 },
                        nodes: { totalOnline: 1, totalBytesLifetime: '1024' }
                    })
                }
                if (pathname === '/api/system/stats/bandwidth') {
                    const period = { current: '1 KiB', previous: '0 B', difference: '0%' }
                    return result({
                        bandwidthLastTwoDays: period,
                        bandwidthLastSevenDays: period,
                        bandwidthLast30Days: period,
                        bandwidthCalendarMonth: period,
                        bandwidthCurrentYear: period
                    })
                }
                if (pathname === '/api/system/health') {
                    await Bun.sleep(250)
                    return result({ runtimeMetrics: [] })
                }
                if (pathname === '/api/subscription-settings/') {
                    return result({
                        uuid: squadUuid,
                        serveJsonAtBaseSubscription: false,
                        randomizeHosts: false,
                        isShowCustomRemarks: true,
                        customRemarks: {
                            expiredUsers: ['Expired'],
                            limitedUsers: ['Limited'],
                            disabledUsers: ['Disabled'],
                            emptyHosts: ['No hosts'],
                            HWIDMaxDevicesExceeded: ['Device limit reached'],
                            HWIDNotSupported: ['Unsupported']
                        },
                        customResponseHeaders: null,
                        responseRules: null,
                        hwidSettings: null,
                        createdAt: '2025-05-01T11:00:00Z',
                        updatedAt: '2025-05-01T11:00:00Z'
                    })
                }
                if (pathname === '/api/hwid/devices/42' && request.method === 'GET') {
                    return result({
                        total: 1,
                        devices: [
                            {
                                hwid: 'fixture-hwid-1',
                                userId: 42,
                                platform: 'macOS',
                                osVersion: '15.2',
                                deviceModel: 'Mac (27.2.1)',
                                userAgent: 'Happ/6.6.0/macos',
                                requestIp: '198.51.100.42',
                                createdAt: userDate,
                                updatedAt: userDate
                            }
                        ]
                    })
                }
                if (
                    pathname === '/api/users/42/subscription-request-history' &&
                    request.method === 'GET'
                ) {
                    return result({
                        total: 1,
                        records: [
                            {
                                id: 207460,
                                userId: 42,
                                requestAt: userDate,
                                requestIp: '198.51.100.42',
                                userAgent: 'Happ/6.6.0/macos catalyst/2612071400547',
                                srrRuleName: 'Xray JSON Clients',
                                srrResponseType: 'XRAY_JSON'
                            }
                        ]
                    })
                }
                if (pathname === '/api/users/' && request.method === 'GET') {
                    await Bun.sleep(250)
                    return result({ total: users.length, users })
                }
                if (pathname.replace(/\/$/, '') === '/api/users' && request.method === 'PATCH') {
                    const body = await readBody<{
                        id: number
                        email?: string | null
                        trafficLimitBytes?: number
                        description?: string | null
                        tag?: string | null
                    }>(request)
                    const valid =
                        body.id === 43 &&
                        body.email === 'edited@example.test' &&
                        !('trafficLimitStrategy' in body) &&
                        (savedUserEdits === 0
                            ? ['trafficLimitBytes', 'description', 'tag'].every(
                                  (field) => !(field in body)
                              )
                            : body.trafficLimitBytes === 0 &&
                              body.description === null &&
                              body.tag === null)
                    if (!valid)
                        return Response.json({ message: 'Incorrect user edit' }, { status: 400 })
                    savedUserEdits++
                    return result(Object.assign(users[1], body))
                }
                if (request.method === 'GET') {
                    const user = users.find(({ id }) => pathname === `/api/users/${id}`)
                    if (user) {
                        if (!requestedUsers.has(user.id)) {
                            requestedUsers.add(user.id)
                            await Bun.sleep(user.id === 42 ? 1500 : 300)
                        }
                        return result(user)
                    }
                }
                if (pathname === '/api/users/bulk/all/update' && request.method === 'POST') {
                    const body = await readBody<{
                        trafficLimitBytes?: number
                        email?: string | null
                    }>(request)
                    if (
                        body.trafficLimitBytes !== 1_572_864 ||
                        body.email !== null ||
                        'status' in body
                    ) {
                        return Response.json(
                            { message: 'Bulk edit serialized the wrong fields' },
                            { status: 400 }
                        )
                    }
                    return new Response(null, { status: 204 })
                }
                if (
                    pathname === '/api/users/bulk/extend-expiration-date' &&
                    request.method === 'POST'
                ) {
                    const body = await readBody<{ extendDays: number; userIds?: number[] }>(request)
                    if (
                        body.extendDays !== 3 ||
                        body.userIds?.length !== 1 ||
                        body.userIds[0] !== 42
                    ) {
                        return Response.json(
                            { message: 'Bulk action targeted the wrong selection' },
                            { status: 400 }
                        )
                    }
                    return new Response(null, { status: 204 })
                }
                if (pathname === '/api/subscription-request-history/stats') {
                    return result({
                        byParsedApp: [{ app: 'Fixture client', count: 19 }],
                        hourlyRequestStats: [5, 11, 3].map((requestCount, hour) => ({
                            dateTime: new Date(Date.UTC(2025, 4, 1, hour)).toISOString(),
                            requestCount
                        }))
                    })
                }
                if (pathname.replace(/\/$/, '') === '/api/subscription-request-history') {
                    return result({
                        total: 2,
                        records: ['2001:db8::42', null].map((requestIp, index) => ({
                            id: 2 - index,
                            userId: 42,
                            requestIp,
                            requestAt: userDate,
                            userAgent: 'Fixture client',
                            srrResponseType: 'MIHOMO',
                            srrRuleName: null
                        }))
                    })
                }
                if (pathname.replace(/\/$/, '') === '/api/node-plugins/torrent-blocker') {
                    return result({
                        total: 1,
                        records: [
                            {
                                id: 1,
                                userId: 42,
                                nodeId: 2,
                                user: { username: users[0].username },
                                node: {
                                    uuid: geoNode.uuid,
                                    name: geoNode.name,
                                    countryCode: geoNode.countryCode
                                },
                                createdAt: userDate,
                                report: {
                                    actionReport: {
                                        blocked: true,
                                        ip: '192.0.2.42',
                                        blockDuration: 60,
                                        willUnblockAt: userDate,
                                        userId: '42',
                                        processedAt: userDate
                                    },
                                    xrayReport: {
                                        email: null,
                                        level: null,
                                        protocol: 'bittorrent',
                                        network: 'tcp',
                                        source: null,
                                        destination: 'example.test',
                                        routeTarget: null,
                                        originalTarget: null,
                                        inboundTag: null,
                                        inboundName: null,
                                        inboundLocal: null,
                                        outboundTag: null,
                                        ts: 0
                                    }
                                }
                            }
                        ]
                    })
                }
                if (pathname === '/api/node-plugins/torrent-blocker/stats') {
                    return result({
                        stats: {
                            totalReports: 1,
                            reportsLast24Hours: 1,
                            distinctNodes: 1,
                            distinctUsers: 1
                        },
                        topUsers: [],
                        topNodes: []
                    })
                }
                if (pathname === '/api/bandwidth-stats/nodes/') {
                    const gigabyte = 1024 ** 3
                    const series = [geoNode, panelNode].map(
                        ({ uuid, name, countryCode }, index) => {
                            const data = (index ? [1, 5, 2] : [2, 1, 4]).map(
                                (amount) => amount * gigabyte
                            )
                            return {
                                uuid,
                                name,
                                countryCode,
                                color: index ? '#be4bdb' : '#339af0',
                                total: data.reduce((total, bytes) => total + bytes, 0),
                                data
                            }
                        }
                    )
                    return result({
                        categories: ['2025-05-01', '2025-05-02', '2025-05-03'],
                        sparklineData: [3, 6, 6].map((amount) => amount * gigabyte),
                        series,
                        topNodes: series
                    })
                }
                if (pathname.startsWith('/api/infra-billing/')) {
                    const date = '2025-05-02T00:00:00Z'
                    const billingProvider = {
                        uuid: '12121212-1212-4212-8212-121212121212',
                        name: 'Fixture Hosting',
                        faviconLink: null,
                        loginUrl: null
                    }
                    if (pathname === '/api/infra-billing/nodes') {
                        if (request.method === 'PATCH') {
                            const body = await readBody<{
                                nextBillingAt: string
                                uuids?: string[]
                            }>(request)
                            if (
                                body.nextBillingAt !== '2025-06-02T00:00:00.000Z' ||
                                body.uuids?.join() !== '23232323-2323-4232-8232-232323232323'
                            ) {
                                return Response.json(
                                    { message: 'Incorrect billing date payload' },
                                    { status: 400 }
                                )
                            }
                            nextBillingDate = body.nextBillingAt
                        }
                        return result({
                            totalBillingNodes: 1,
                            billingNodes: [
                                {
                                    uuid: '23232323-2323-4232-8232-232323232323',
                                    nodeUuid: geoNode.uuid,
                                    name: null,
                                    providerUuid: billingProvider.uuid,
                                    provider: billingProvider,
                                    node: {
                                        uuid: geoNode.uuid,
                                        name: geoNode.name,
                                        countryCode: geoNode.countryCode
                                    },
                                    nextBillingAt: nextBillingDate,
                                    createdAt: date,
                                    updatedAt: date
                                }
                            ],
                            availableBillingNodes: [],
                            totalAvailableBillingNodes: 0,
                            stats: {
                                upcomingNodesCount: 0,
                                currentMonthPayments: 12.5,
                                totalSpent: 12.5
                            }
                        })
                    }
                    if (pathname === '/api/infra-billing/providers') {
                        return result({
                            total: 1,
                            providers: [
                                {
                                    ...billingProvider,
                                    createdAt: date,
                                    updatedAt: date,
                                    billingHistory: { totalAmount: 12.5, totalBills: 1 },
                                    billingNodes: [
                                        {
                                            name: geoNode.name,
                                            details: {
                                                nodeUuid: geoNode.uuid,
                                                countryCode: geoNode.countryCode
                                            }
                                        }
                                    ]
                                }
                            ]
                        })
                    }
                    if (pathname === '/api/infra-billing/history') {
                        return result({
                            total: 1,
                            records: [
                                {
                                    uuid: '34343434-3434-4343-8343-343434343434',
                                    providerUuid: billingProvider.uuid,
                                    provider: billingProvider,
                                    amount: 12.5,
                                    billedAt: date
                                }
                            ]
                        })
                    }
                }
                if (pathname === '/api/hwid/devices/stats') {
                    return result({
                        byPlatform: [
                            {
                                platform: 'Android',
                                count: 200,
                                byApp: [
                                    { app: 'Fixture client', count: 199 },
                                    { app: 'Rare client', count: 1 }
                                ]
                            }
                        ],
                        stats: {
                            totalUniqueDevices: 200,
                            totalHwidDevices: 200,
                            averageHwidDevicesPerUser: 1
                        }
                    })
                }
                if (pathname === '/api/hwid/devices') return result({ devices: [], total: 0 })
                if (pathname === '/api/hwid/devices/top-users') {
                    const start = Number(searchParams.get('start') ?? 0)
                    const size = Number(searchParams.get('size') ?? 5)
                    const users = Array.from({ length: 6 }, (_, index) => ({
                        id: index === 0 ? 42 : 100 + index,
                        username: `device-user-${index + 1}`,
                        devicesCount: 10 - index
                    }))
                    return result({ users: users.slice(start, start + size), total: users.length })
                }
                if (pathname === '/api/subscription-templates/') {
                    if (request.method === 'POST') {
                        const body = await readBody<{ name: string; templateType: string }>(request)
                        if (body.name !== 'New template' || body.templateType !== 'MIHOMO')
                            return new Response(null, { status: 400 })
                        createdTemplate = {
                            uuid: mihomoUuid,
                            viewPosition: 0,
                            name: body.name,
                            tags: [],
                            templateType: body.templateType,
                            templateJson: null,
                            encodedTemplateYaml: null
                        }
                        return result(createdTemplate)
                    }
                    return result({
                        total: 1,
                        templates: [
                            {
                                uuid: mihomoUuid,
                                viewPosition: 0,
                                name: createdTemplate?.name ?? 'Fixture Mihomo',
                                tags: [],
                                templateType: 'MIHOMO',
                                templateJson: null,
                                encodedTemplateYaml: null
                            }
                        ]
                    })
                }
                if (pathname === `/api/subscription-templates/${mihomoUuid}` && createdTemplate)
                    return result(createdTemplate)
                const validationCase = templateValidationCases.find(
                    ({ uuid }) => pathname === `/api/subscription-templates/${uuid}`
                )
                if (validationCase) {
                    const { type, uuid, syntaxError } = validationCase
                    return result({
                        uuid,
                        viewPosition: 0,
                        name: `Diagnostic ${type}`,
                        tags: [],
                        templateType: type,
                        templateJson: type === 'SINGBOX' ? { log: { level: 'quiet' } } : null,
                        encodedTemplateYaml:
                            type === 'SINGBOX'
                                ? null
                                : btoa(
                                      syntaxError
                                          ? 'rules: [foo'
                                          : 'mixed-port: 7890\nredir-port: 78921231231212\n'
                                  )
                    })
                }
                if (pathname === `/api/external-squads/${externalUuid}`)
                    return result(externalSquad)
                if (pathname === GetRemnawaveSettingsCommand.TSQ_url)
                    return result({
                        passkeySettings: { enabled: false, rpId: null, origin: null },
                        oauth2Settings: null,
                        passwordSettings: { enabled: true },
                        brandingSettings: { title: null, logoUrl: null }
                    })
                if (pathname === GetPasskeysCommand.TSQ_url) return result({ passkeys: [] })
                if (pathname === GetApiTokenScopesCommand.TSQ_url) {
                    return result(
                        await Bun.file(
                            new URL('../../backend/internal/contracts/scopes.json', import.meta.url)
                        ).json()
                    )
                }
                if (pathname === GetApiTokensCommand.TSQ_url) {
                    if (request.method === 'POST') {
                        const body = await readBody<{
                            name: string
                            scopes: string[]
                            expiresInDays: number
                        }>(request)
                        if (
                            body.name !== 'Node logs' ||
                            body.expiresInDays !== 30 ||
                            body.scopes.join() !== 'nodes:logs'
                        )
                            return new Response(null, { status: 400 })
                        const createdAt = new Date().toISOString()
                        return result({
                            uuid: crypto.randomUUID(),
                            name: body.name,
                            scopes: body.scopes,
                            createdAt,
                            updatedAt: createdAt,
                            expireAt: new Date(Date.now() + 30 * 86400000).toISOString(),
                            token: 'test-node-logs'
                        })
                    }
                    return result({ tokens: [] })
                }
                if (pathname === '/api/external-squads/') {
                    if (request.method === 'POST') {
                        const body = await readBody<{ name: string }>(request)
                        if (body.name !== 'New external squad')
                            return new Response(null, { status: 400 })
                        return result(externalSquad)
                    }
                    if (request.method === 'PATCH') {
                        const { uuid, templates, subscriptionSettings } = await readBody<{
                            uuid: string
                            templates?: { templateType: string; templateUuid: string }[]
                            subscriptionSettings?: { randomizeHosts?: boolean }
                        }>(request)
                        const preservesTemplates =
                            templates?.length === 2 &&
                            templates.some(
                                ({ templateType, templateUuid }) =>
                                    templateType === 'XRAY_BASE64' && templateUuid === base64Uuid
                            ) &&
                            templates.some(
                                ({ templateType, templateUuid }) =>
                                    templateType === 'MIHOMO' && templateUuid === mihomoUuid
                            )
                        if (
                            uuid !== externalUuid ||
                            (!preservesTemplates && subscriptionSettings?.randomizeHosts !== true)
                        ) {
                            return new Response(null, { status: 400 })
                        }
                        externalSquad = {
                            ...externalSquad,
                            templates: templates ?? externalSquad.templates,
                            subscriptionSettings:
                                subscriptionSettings ?? externalSquad.subscriptionSettings
                        }
                        return result(externalSquad)
                    }
                    return result({ total: 1, externalSquads: [externalSquad] })
                }
                if (pathname === '/api/internal-squads/' || pathname === '/api/internal-squads') {
                    if (request.method === 'POST') {
                        const body = await readBody<{ name: string; inbounds: string[] }>(request)
                        if (
                            body.name !== 'New internal squad' ||
                            JSON.stringify(body.inbounds) !== '[]'
                        )
                            return new Response(null, { status: 400 })
                        return result(savedSquad())
                    }
                    if (request.method === 'PATCH') {
                        const { uuid, inbounds, name } = await readBody<{
                            uuid: string
                            inbounds?: string[]
                            name?: string
                        }>(request)
                        if (
                            uuid !== squadUuid ||
                            name !== undefined ||
                            inbounds?.length !== 2 ||
                            !inbounds.includes(inbound.uuid) ||
                            !inbounds.includes(extraInbound.uuid)
                        ) {
                            return new Response(null, { status: 400 })
                        }
                        squadInbounds = [inbound, extraInbound]
                        return result(savedSquad())
                    }
                    return result({ total: 1, internalSquads: [savedSquad()] })
                }
                if (pathname === `/api/internal-squads/${squadUuid}`) return result(savedSquad())
                if (pathname === '/api/profile-templates') {
                    return result({
                        templates: ['Base', 'Empty', 'Fleet', 'Batch'].map((name) => ({
                            uuid: name.toLowerCase(),
                            name,
                            revision: 'a'
                        })),
                        variables: [{ uuid: 'vars', name: 'DE variables', revision: 'a' }],
                        profiles: profiles.map(({ uuid, name }) => ({
                            uuid,
                            name,
                            revision: '1',
                            templateUuid: uuid === inbound.profileUuid ? 'base' : null,
                            variablesUuid: uuid === inbound.profileUuid ? 'vars' : null
                        }))
                    })
                }
                if (pathname === '/api/profile-variables/vars')
                    return result({
                        uuid: 'vars',
                        name: 'DE variables',
                        revision: 'a',
                        source: '{"port":443}'
                    })
                const source = ['Base', 'Empty', 'Fleet', 'Batch'].find(
                    (name) => pathname === `/api/profile-templates/${name.toLowerCase()}`
                )
                if (source)
                    return result({
                        uuid: source.toLowerCase(),
                        name: source,
                        revision: 'a',
                        source: '{"port": {{ .Vars.port }}, "tag": "demo"}'
                    })
                if (
                    pathname === '/api/profile-templates/preview' ||
                    pathname === '/api/profile-templates/apply'
                ) {
                    const body = await readBody<{
                        uuid: string
                        token: string
                        confirmRemoval: boolean
                    }>(request)
                    const apply = pathname.endsWith('/apply')
                    if (body.uuid !== 'base') {
                        const length =
                            body.uuid === 'fleet'
                                ? 3
                                : body.uuid === 'batch'
                                  ? 5
                                  : body.uuid === 'vars'
                                    ? 1
                                    : 0
                        return result({
                            uuid: body.uuid,
                            token: 'checked',
                            operation: '',
                            destructive: false,
                            profiles: Array.from({ length }, (_, index) => ({
                                uuid: `de-${index + 1}`,
                                name: `DE-${index + 1}`,
                                before: {},
                                config: { privateKey: 'fixture-secret' },
                                computed:
                                    index === 1
                                        ? {
                                              log: {
                                                  loglevel:
                                                      body.uuid === 'batch'
                                                          ? 'INVALID'.repeat(100)
                                                          : 42
                                              }
                                          }
                                        : {},
                                changed: true,
                                removed: [],
                                hosts: [],
                                squads: [],
                                nodes:
                                    length === 3
                                        ? Array.from({ length: 6 }, (_, n) => {
                                              const id = (index * 5 + n) % 15
                                              return {
                                                  uuid: `target-${id}`,
                                                  name: `node-${id}`,
                                                  disabled: id % 5 === 0,
                                                  selected: true
                                              }
                                          })
                                        : []
                            }))
                        })
                    }
                    if (apply && (body.token !== 'checked' || !body.confirmRemoval))
                        return new Response(null, { status: 409 })
                    return result({
                        uuid: 'base',
                        token: 'checked',
                        operation: apply ? 'op' : '',
                        destructive: true,
                        profiles: [
                            {
                                name: 'DE',
                                uuid: 'de',
                                before: { inbounds: [{ tag: 'old' }] },
                                config: {},
                                computed: {},
                                changed: true,
                                nodes: ['first', 'second', 'third'].map((name) => ({
                                    name,
                                    uuid: name,
                                    disabled: name === 'third',
                                    selected: true
                                })),
                                removed: ['old'],
                                hosts: ['DE Host'],
                                squads: ['Friends']
                            }
                        ]
                    })
                }
                if (pathname === '/api/profile-templates/operations/op')
                    return result([
                        { uuid: 'first', state: 'completed', error: '' },
                        { uuid: 'second', state: 'failed', error: 'previous config retained' }
                    ])
                if (pathname === '/api/config-profiles/' || pathname === '/api/config-profiles') {
                    if (request.method === 'POST') {
                        const { name, config } = await readBody<{
                            name: string
                            config?: { inbounds?: { protocol: string }[]; outbounds?: unknown[] }
                        }>(request)
                        if (
                            name !== 'New profile' ||
                            config?.inbounds?.[0]?.protocol !== 'shadowsocks' ||
                            config?.outbounds?.length !== 2
                        )
                            return new Response(null, { status: 400 })
                        return result(profiles.find(({ uuid }) => uuid === inbound.profileUuid))
                    }
                    if (request.method === 'PATCH') {
                        const { uuid, name, config } = await readBody<{
                            uuid: string
                            name?: string
                            config?: Record<string, unknown>
                        }>(request)
                        if (config && configSaveAttempts++ === 0) {
                            return Response.json(
                                { message: 'duplicate inbound tag "fixture-inbound"' },
                                { status: 400 }
                            )
                        }
                        const profile = profiles.find((item) => item.uuid === uuid)
                        if (profile && config) {
                            configSavedAt = new Date().toISOString()
                            profile.config = config
                            profile.updatedAt = configSavedAt
                            applyPolls = 0
                            return result(profile)
                        }
                        if (!profile || !name) return new Response(null, { status: 400 })
                        profile.name = name
                        return result(profile)
                    }
                    return profileList()
                }
                if (request.method === 'GET') {
                    const profile = profiles.find(
                        ({ uuid }) => pathname === `/api/config-profiles/${uuid}`
                    )
                    if (profile) return result(profile)
                }
                if (pathname === `/api/config-profiles/${inbound.profileUuid}/inbounds`) {
                    return result({ total: 1, inbounds: [inbound] })
                }
                if (pathname === `/api/config-profiles/${inbound.profileUuid}/computed-config`) {
                    return result({
                        ...profiles.find(({ uuid }) => uuid === inbound.profileUuid),
                        config: { fixture: 'fixture-computed' }
                    })
                }
                if (
                    pathname === '/api/config-profiles/actions/reorder' &&
                    request.method === 'POST'
                ) {
                    const { items } = await readBody<{ items: ReorderItem[] }>(request)
                    if (
                        items.length !== 2 ||
                        items[0]?.uuid !== profiles[1].uuid ||
                        items[1]?.uuid !== profiles[0].uuid ||
                        items[0].viewPosition !== 0 ||
                        items[1].viewPosition !== 1
                    ) {
                        return new Response(null, { status: 400 })
                    }
                    profiles.reverse().forEach((profile, index) => {
                        profile.viewPosition = index
                    })
                    return profileList()
                }
                if (pathname === '/api/config-profiles/tags' && request.method === 'PATCH') {
                    const body = await readBody<TagsPatch>(request)
                    if (
                        body.uuid !== profiles[0].uuid ||
                        JSON.stringify(body.tags) !== '["STAGE"]'
                    ) {
                        return new Response(null, { status: 400 })
                    }
                    profiles[0].tags = body.tags
                    return result({ uuid: body.uuid, tags: body.tags })
                }
                if (pathname === '/api/snippets/' || pathname === '/api/snippets') {
                    if (request.method === 'PATCH') {
                        const body = await readBody<unknown>(request)
                        if (JSON.stringify(body) !== JSON.stringify(fragments[0])) {
                            return new Response(null, { status: 400 })
                        }
                    } else if (request.method === 'DELETE') {
                        const body = await readBody<{ name: string }>(request)
                        if (body.name !== fragments[0]?.name)
                            return new Response(null, { status: 400 })
                        fragments.pop()
                        return new Response(null, { status: 204 })
                    } else if (request.method !== 'GET') {
                        return new Response(null, { status: 405 })
                    }
                    return result({ total: fragments.length, snippets: fragments })
                }
                if (pathname === '/api/snippets/actions/sync' && request.method === 'POST') {
                    const body = await readBody<{ name: string }>(request)
                    return new Response(null, {
                        status: body.name === snippetName ? 204 : 400
                    })
                }
                if (pathname === '/api/internal-squads/tags' && request.method === 'PATCH') {
                    const body = await readBody<TagsPatch>(request)
                    if (body.uuid !== squadUuid || JSON.stringify(body.tags) !== '["DEMO"]') {
                        return new Response(null, { status: 400 })
                    }
                    tags = body.tags
                    return result({ uuid: squadUuid, tags })
                }
                if (
                    pathname === `/api/internal-squads/${squadUuid}/bulk-actions/add-users` &&
                    request.method === 'POST'
                ) {
                    membersCount = 2
                    return new Response(null, { status: 204 })
                }
                if (
                    pathname === `/api/internal-squads/${squadUuid}/bulk-actions/remove-users` &&
                    request.method === 'DELETE'
                ) {
                    membersCount = 0
                    return new Response(null, { status: 204 })
                }
                if (pathname === `/api/internal-squads/${squadUuid}/accessible-nodes`) {
                    return result({
                        squadUuid,
                        accessibleNodes: [
                            {
                                uuid: '22222222-2222-4222-8222-222222222222',
                                nodeName: 'Demo node',
                                countryCode: 'US',
                                configProfileUuid: '33333333-3333-4333-8333-333333333333',
                                configProfileName: 'Demo profile',
                                activeInbounds: ['Demo inbound']
                            }
                        ]
                    })
                }
                if (pathname === `/api/bandwidth-stats/internal-squads/${squadUuid}/usage`) {
                    if (
                        !searchParams.get('start') ||
                        !searchParams.get('end') ||
                        searchParams.get('limit') !== '250'
                    ) {
                        return new Response(null, { status: 400 })
                    }
                    const threshold = searchParams.get('minTotalBytes')
                    if (threshold === '107374182400') {
                        return result({ squadUuid, users: [], nextCursor: null, hasMore: false })
                    }
                    if (threshold !== '1610612736') return new Response(null, { status: 400 })
                    const cursor = searchParams.get('cursor')
                    if (cursor === '42') {
                        return result({
                            squadUuid,
                            users: [{ id: 43, totalBytes: 2 ** 31 }],
                            nextCursor: null,
                            hasMore: false
                        })
                    }
                    if (cursor !== null) return new Response(null, { status: 400 })
                    return result({
                        squadUuid,
                        users: [{ id: 42, totalBytes: 2 ** 31 }],
                        nextCursor: '42',
                        hasMore: true
                    })
                }
                if (pathname === '/api/node-plugins/shared-lists') {
                    return result({
                        total: 2,
                        sharedLists: [
                            { name: 'Network/office', type: 'ipList', itemsCount: 3 },
                            { name: 'Network/providers', type: 'asList', itemsCount: 2 }
                        ]
                    })
                }
                const fixturePlugin = {
                    uuid: '11111111-4444-4111-8111-111111111111',
                    viewPosition: 0,
                    name: 'Fixture plugin',
                    tags: [],
                    pluginConfig: {}
                }
                if (pathname === '/api/node-plugins/' || pathname === '/api/node-plugins') {
                    if (request.method === 'POST') {
                        const body = await readBody<{ name: string }>(request)
                        if (body.name !== 'New plugin') return new Response(null, { status: 400 })
                        return result(fixturePlugin)
                    }
                    return result({ total: 1, nodePlugins: [fixturePlugin] })
                }
                if (pathname === `/api/node-plugins/${fixturePlugin.uuid}`)
                    return result(fixturePlugin)
                if (pathname.startsWith('/api/connections/by-node/')) {
                    const node = nodes.find(({ uuid }) => pathname.endsWith(`/${uuid}`))
                    if (!node) return new Response(null, { status: 404 })
                    if (request.method === 'POST')
                        return Response.json({ response: { jobId: node.uuid } }, { status: 201 })
                    return result({
                        isCompleted: true,
                        isFailed: false,
                        result: {
                            success: true,
                            nodeUuid: node.uuid,
                            users: [
                                {
                                    userId: node.id,
                                    ips: [
                                        {
                                            ip: `192.0.2.${10 + node.id}`,
                                            lastSeen: new Date().toISOString()
                                        }
                                    ]
                                }
                            ]
                        }
                    })
                }
                if (pathname === '/api/nodes' || pathname === '/api/nodes/') {
                    if (request.method === 'POST') {
                        const body = await readBody<{ name: string; address: string }>(request)
                        return body.name === setupNode.name && body.address === setupNode.address
                            ? Response.json({ response: setupNode }, { status: 201 })
                            : new Response(null, { status: 400 })
                    }
                    if (applyPolls < 3) {
                        if (configSavedAt) applyPolls++
                        const currentNodes = nodes.map((node) => ({
                            ...node,
                            configProfile: {
                                ...node.configProfile,
                                activeConfigProfileUuid: profiles[0].uuid
                            },
                            isDisabled: node === legacyNode,
                            isConnecting: node === geoNode && applyPolls === 2,
                            lastStatusChange:
                                applyPolls >= 2 && (node === panelNode || applyPolls === 3)
                                    ? configSavedAt
                                    : node.createdAt,
                            lastStatusMessage:
                                node === panelNode
                                    ? applyPolls >= 2
                                        ? 'Fixture Xray rejected the config'
                                        : 'Previous config rejected'
                                    : null
                        }))
                        return result(
                            configSavedAt
                                ? currentNodes
                                : [...currentNodes, ...previouslyRejectedNodes]
                        )
                    }
                    return result(nodes)
                }
                if (pathname === '/api/nodes/actions/restart-all' && request.method === 'POST') {
                    const { forceRestart } = await readBody<{ forceRestart?: boolean }>(request)
                    if (typeof forceRestart !== 'boolean')
                        return new Response(null, { status: 400 })
                    restartModes.push(forceRestart)
                    return new Response(null, { status: 204 })
                }
                if (pathname === `/api/nodes/${setupNode.uuid}`) {
                    const attempt = setupPolls++
                    if (attempt === 0) return result(setupNode)
                    return result({
                        ...setupNode,
                        isConnecting: false,
                        isConnected: attempt > 1,
                        lastStatusMessage: attempt === 1 ? 'Fixture connection failed' : null
                    })
                }
                if (pathname === '/api/nodes/actions/reorder' && request.method === 'POST') {
                    const { nodes: order } = await readBody<{ nodes: ReorderItem[] }>(request)
                    const reordered = order.map(({ uuid, viewPosition }) => {
                        const node = nodes.find((item) => item.uuid === uuid)
                        if (!node) throw new Error(`Unknown fixture node ${uuid}`)
                        node.viewPosition = viewPosition
                        return node
                    })
                    nodes.splice(0, nodes.length, ...reordered)
                    return result(nodes)
                }
                if (pathname === `/api/metadata/node/${geoNode.uuid}`) {
                    return result({ metadata: { location: 'fixture-location' } })
                }
                const node = nodes.find(({ uuid }) => pathname === `/api/nodes/${uuid}`)
                if (node) return result(node === geoNode ? { ...node, system: nodeSystem } : node)
                const updateNode = nodes.find(({ uuid }) =>
                    pathname.startsWith(`/api/nodes/${uuid}/updates`)
                )
                if (updateNode && pathname.endsWith('/apply') && request.method === 'POST') {
                    const body = await readBody<{ type: string }>(request)
                    if (updateNode === legacyNode && body.type === 'core') {
                        return Response.json({ errorCode: 'GW_NODE_LOCAL_CORE' }, { status: 409 })
                    }
                    if (
                        (updateNode === geoNode && body.type === 'node') ||
                        (updateNode === panelNode && body.type === 'core')
                    ) {
                        return result({ accepted: true })
                    }
                    return Response.json(
                        { message: `Unexpected ${body.type} update for ${updateNode.name}` },
                        { status: 400 }
                    )
                }
                if (updateNode && request.method === 'GET') {
                    const core = searchParams.get('repo') === 'XTLS/Xray-core'
                    if (core && updateNode === geoNode) {
                        return Response.json(
                            { message: 'Local core requested Xray releases' },
                            { status: 400 }
                        )
                    }
                    return result({
                        architecture: 'arm64',
                        os: 'linux',
                        allReleases: [
                            {
                                tag_name: 'v1.0.0',
                                prerelease: false,
                                assets: [
                                    {
                                        name: core
                                            ? 'Xray-linux-arm64-v8a.zip'
                                            : 'gowave-node-linux-arm64',
                                        browser_download_url: 'https://example.invalid/release',
                                        size: 1
                                    }
                                ]
                            }
                        ]
                    })
                }
                if (
                    pathname === `/api/connections/geocheck/${geoNode.uuid}` &&
                    request.method === 'POST'
                ) {
                    const body = await readBody<{ ip?: string; interface?: string }>(request)
                    if (!body.ip && !body.interface) return result({ jobId: 'browser-geo-failed' })
                    if (body.ip !== geoNode.address) return new Response(null, { status: 400 })
                    return result({ jobId: 'browser-geo' })
                }
                if (
                    pathname === '/api/connections/geocheck/browser-geo-failed' &&
                    request.method === 'GET'
                ) {
                    return result({
                        isCompleted: false,
                        isFailed: true,
                        result: {
                            success: false,
                            nodeUuid: geoNode.uuid,
                            image: null,
                            rawReport: null,
                            message: 'node disabled'
                        }
                    })
                }
                if (
                    pathname === '/api/connections/geocheck/browser-geo' &&
                    request.method === 'GET'
                ) {
                    if (geoPolls++ < 2)
                        return result({ isCompleted: false, isFailed: false, result: null })
                    return result({
                        isCompleted: true,
                        isFailed: false,
                        result: {
                            success: true,
                            nodeUuid: geoNode.uuid,
                            image: {
                                format: 'svg',
                                media_type: 'image/svg+xml',
                                encoding: 'base64',
                                data: btoa(
                                    '<svg xmlns="http://www.w3.org/2000/svg" width="120" height="80"><rect width="120" height="80" fill="teal"/></svg>'
                                )
                            },
                            rawReport: {
                                connectivity: {
                                    targets: [
                                        {
                                            name: 'Example trace',
                                            verdict: 'direct',
                                            rtt_ms: 12,
                                            hops: []
                                        },
                                        {
                                            name: 'Transit trace',
                                            host: 'example.test',
                                            verdict: 'transit',
                                            rtt_ms: 21,
                                            hops: [
                                                {
                                                    ttl: 1,
                                                    addr: '192.0.2.1',
                                                    asn: 64500,
                                                    as_name: 'Example network',
                                                    avg_ms: 3,
                                                    loss: 0,
                                                    recv: 3,
                                                    sent: 3
                                                }
                                            ]
                                        }
                                    ]
                                }
                            },
                            message: null
                        }
                    })
                }
                if (pathname === '/api/system/metadata') {
                    const commit = {
                        commitSha: '1234567890abcdef',
                        commitUrl: 'https://github.com/gowave-labs/gowave/commit/1234567890abcdef'
                    }
                    return result({
                        version: '1.2.3',
                        build: { time: '2025-05-01T11:00:00Z', number: '1' },
                        git: { backend: { ...commit, branch: 'main' }, frontend: commit }
                    })
                }
                if (pathname === '/api/system/updates/status') {
                    return Response.json({ status: null, requestPending: false })
                }
                if (pathname === '/api/system/updates/check') {
                    const channel = searchParams.get('channel') || 'stable'
                    const manualUpdate = channel === 'stable'
                    if (!manualUpdate) await Bun.sleep(250)
                    return Response.json({
                        channel: 'stable',
                        targetChannel: channel,
                        currentVersion: '1.2.3',
                        latestVersion: manualUpdate ? '1.2.4' : 'dev',
                        hasUpdate: true,
                        checkedAt: '2025-05-01T11:00:00Z',
                        isDocker: false,
                        canAutoUpdate: !manualUpdate,
                        updateCommand: manualUpdate
                            ? `download https://example.test/${'release/'.repeat(40)}install.sh`
                            : undefined
                    })
                }
                if (pathname === '/api/system/stats/recap') {
                    return result({
                        thisMonth: { users: 2, traffic: '512' },
                        total: {
                            users: 14,
                            nodes: 2,
                            traffic: '1024',
                            nodesRam: '0',
                            nodesCpuCores: 0,
                            distinctCountries: 1
                        },
                        version: 'v0.0.0-browser-test',
                        initDate: '2025-05-01T11:00:00Z'
                    })
                }
                return new Response(null, { status: 404 })
            }
            if (!pathname.startsWith(panel)) return new Response(null, { status: 404 })
            if (pathname === `${panel}__verify.js`) {
                return new Response(
                    `(${verify.toString()})(${JSON.stringify({ hasChecker, externalUuid, mihomoUuid, squadUuid, hostUuid, templateValidationCases })});`,
                    {
                        headers: { 'Content-Type': 'text/javascript' }
                    }
                )
            }
            const relative = pathname.slice(panel.length)
            if (relative === 'assets/checker_bg.wasm' && failChecker) {
                failChecker = false
                await Bun.sleep(350)
                return new Response(null, { status: 503 })
            }
            const asset = Bun.file(join(output, relative))
            if (relative.includes('.')) {
                if (/^assets\/Users-[^/]+\.js$|^lotties\/[^/]+\.lottie$/.test(relative)) {
                    await Bun.sleep(250)
                }
                if (await asset.exists()) return new Response(asset)
                if (relative === 'assets/mihomo.schema.json')
                    return Response.json({
                        type: 'object',
                        properties: { 'redir-port': { type: 'integer', maximum: 65535 } }
                    })
                if (relative === 'assets/singbox.schema.json')
                    return Response.json({
                        type: 'object',
                        properties: {
                            log: {
                                type: 'object',
                                properties: { level: { enum: ['debug', 'info', 'warn'] } }
                            }
                        }
                    })
                return new Response(null, { status: 404 })
            }
            return new Response(entry, { headers: { 'Content-Type': 'text/html' } })
        }
    })
    return { server, url: new URL(`${panel}dashboard/tools/quick-open`, server.url).href }
}
