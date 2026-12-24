import { useEffect, useState } from 'react'
import { Button, Drawer, Flex, Menu, Text } from '@gravity-ui/uikit'
import { ArrowRotateLeft, Ellipsis, FolderOpen, Pencil, Plus, FloppyDisk, TrashBin } from '@gravity-ui/icons'

import {
    canEditSavedView,
    deleteSavedView,
    updateSavedView,
    type SavedView,
    type SavedViewData,
} from '@/api/savedViews'
import { unshownRefusals } from '@/api/refusal'
import type { Source } from '@/api/sources'
import { useErrorToast, useNotify } from '@/app/useResponseToast'
import { ConfirmDialog } from '@/components/common/ConfirmDialog'
import { ManagedLabel } from '@/components/common/ManagedLabel'
import { SavedViewForm } from './SavedViewForm'
import { SavedViewsList } from './SavedViewsList'
import drawer from '@/components/common/drawer.module.css'
import styles from './SavedViews.module.css'

/** Long view names are truncated in the bar and shown in full on hover. */
function shorten(name: string): string {
    return name.length > 48 ? `${name.slice(0, 45)}…` : name
}

interface SavedViewsProps {
    source: Source
    /** The view currently applied, or null for the unsaved default view. */
    currentView: SavedView | null
    /** The explorer state a new or re-saved view should capture. */
    viewData: SavedViewData
    /** Applies a view, or null to reset to the default. */
    onChange: ViewChangeHandler
}

/**
 * Applies a view, or null to reset to the default.
 *
 * `applied` distinguishes a view the reader CHOSE — whose parameters replace
 * what is on screen and want an Execute — from one that merely became current
 * because it was just saved from the parameters already showing.
 *
 * `inPlace` is for a change that leaves the parameters alone: the current view
 * is replaced where it is, with no navigation.
 */
export type ViewChangeHandler = (view: SavedView | null, options?: { applied?: boolean; inPlace?: boolean }) => void

/**
 * The saved-views control: the name of the view in effect, a menu of actions on
 * it, and a drawer listing everything available on this source.
 */
export function SavedViews({ source, currentView, viewData, onChange }: SavedViewsProps) {
    const notify = useNotify()
    const toastError = useErrorToast()

    const [menuOpen, setMenuOpen] = useState(false)
    const [listOpen, setListOpen] = useState(false)
    const [formOpen, setFormOpen] = useState(false)
    /** The view the form edits; null means the form creates a new one. */
    const [editing, setEditing] = useState<SavedView | null>(null)
    const [deleteOpen, setDeleteOpen] = useState(false)
    const [busy, setBusy] = useState(false)

    const editable = currentView !== null && canEditSavedView(currentView)

    /**
     * Dismiss the list on a click elsewhere.
     *
     * The drawer has no veil, so clicks reach the page underneath and it would
     * otherwise only close by picking a view or pressing the X.
     *
     * mousedown rather than click: the click that OPENED the drawer has already
     * finished dispatching by the time this effect attaches, so the drawer
     * cannot close itself on the very interaction that opened it.
     */
    useEffect(() => {
        if (!listOpen) {
            return
        }
        const onMouseDown = (event: globalThis.MouseEvent) => {
            const target = event.target as Element | null
            if (!target?.closest) {
                return
            }
            if (target.closest('[data-qa="saved-views-list"]') || target.closest('.g-drawer')) {
                return
            }
            // The Views button toggles, so let its own handler do the closing —
            // firing here too would close on mousedown and reopen on click.
            // (On a wide screen the drawer covers this button anyway, and the
            // clause above has already returned.)
            if (target.closest('[data-qa="saved-views-open"]')) {
                return
            }
            // Anything floating above it — the actions menu, the form, the
            // delete confirmation — is not "outside".
            if (target.closest('.g-popup') || target.closest('.g-dialog')) {
                return
            }
            setListOpen(false)
        }
        document.addEventListener('mousedown', onMouseDown)
        return () => document.removeEventListener('mousedown', onMouseDown)
    }, [listOpen])

    /** Overwrite the current view's stored state with what is on screen. */
    const save = async () => {
        if (!currentView) {
            return
        }
        setBusy(true)
        const response = await updateSavedView(source.slug, currentView.slug, {
            scope: currentView.scope,
            name: currentView.name,
            description: currentView.description,
            shared: currentView.shared,
            data: viewData,
        })
        setBusy(false)
        if (response.result && response.validation.result) {
            notify('View saved')
            if (response.data) {
                onChange(response.data)
            }
            return
        }
        if (!response.aborted) {
            toastError(
                [...response.errors, ...unshownRefusals(response.validation)].join('; ') || 'Failed to save view',
            )
        }
    }

    const remove = async () => {
        if (!currentView) {
            return
        }
        setBusy(true)
        const response = await deleteSavedView(source.slug, currentView.slug)
        setBusy(false)
        if (response.result) {
            notify('View deleted')
            setDeleteOpen(false)
            onChange(null, { applied: true })
            return
        }
        if (!response.aborted) {
            toastError(response.errors.join('; ') || 'Failed to delete view')
        }
    }

    const runAndClose = (action: () => void) => {
        setMenuOpen(false)
        action()
    }

    return (
        <Flex gap="spacing-1" alignItems="center">
            <div className={styles.name} title={currentView?.name}>
                <Text variant="subheader-1">{shorten(currentView?.name ?? 'Default view')}</Text>
            </div>
            <ManagedLabel manager={currentView?.manager} />

            {/* Menu owns its popup and the trigger: the button opens it, a
                click elsewhere or Escape closes it. */}
            <Menu
                open={menuOpen}
                onOpenChange={setMenuOpen}
                placement="bottom-start"
                trigger={
                    <Button view="flat" loading={busy} qa="saved-views-menu">
                        <Button.Icon>
                            <Ellipsis />
                        </Button.Icon>
                    </Button>
                }
            >
                {/* Only for a view you may modify — re-saving someone
                    else's shared view is not yours to do. */}
                {editable && (
                    <Menu.Item icon={<FloppyDisk />} onClick={() => runAndClose(() => void save())}>
                        Save
                    </Menu.Item>
                )}
                <Menu.Item
                    icon={<Plus />}
                    onClick={() =>
                        runAndClose(() => {
                            setEditing(null)
                            setFormOpen(true)
                        })
                    }
                >
                    Save new view as…
                </Menu.Item>
                {editable && (
                    <Menu.Item
                        icon={<Pencil />}
                        onClick={() =>
                            runAndClose(() => {
                                setEditing(currentView)
                                setFormOpen(true)
                            })
                        }
                    >
                        Edit view
                    </Menu.Item>
                )}
                {currentView !== null && (
                    <Menu.Item
                        icon={<ArrowRotateLeft />}
                        onClick={() => runAndClose(() => onChange(null, { applied: true }))}
                    >
                        Reset to default view
                    </Menu.Item>
                )}
                {editable && (
                    <Menu.Item
                        icon={<TrashBin />}
                        theme="danger"
                        onClick={() => runAndClose(() => setDeleteOpen(true))}
                    >
                        Delete
                    </Menu.Item>
                )}
            </Menu>

            <Button view="flat" onClick={() => setListOpen(!listOpen)} selected={listOpen} qa="saved-views-open">
                <Button.Icon>
                    <FolderOpen />
                </Button.Icon>
                Views
            </Button>

            {/* Non-modal, matching the row drawer: the controls behind it stay
                readable while you pick. */}
            <Drawer
                open={listOpen}
                onOpenChange={setListOpen}
                placement="right"
                hideVeil
                className={drawer.root}
                contentClassName={`${drawer.sheet} ${styles.drawer}`}
            >
                {listOpen && (
                    <SavedViewsList
                        source={source}
                        currentView={currentView}
                        onSelect={(view) => {
                            setListOpen(false)
                            onChange(view, { applied: true })
                        }}
                        onClose={() => setListOpen(false)}
                    />
                )}
            </Drawer>

            {/* Keyed so the fields re-seed from whichever view is being edited
                rather than keeping the previous one's values. */}
            {formOpen && (
                <SavedViewForm
                    key={editing?.slug ?? 'new'}
                    open={formOpen}
                    onClose={() => setFormOpen(false)}
                    source={source}
                    view={editing}
                    data={viewData}
                    onSaved={onChange}
                    onUnmanaged={(view) => {
                        setEditing(view)
                        onChange(view, { inPlace: true })
                    }}
                />
            )}

            <ConfirmDialog
                open={deleteOpen}
                caption="Delete view"
                loading={busy}
                onConfirm={() => void remove()}
                onClose={() => setDeleteOpen(false)}
            >
                Are you sure you want to delete <b>{currentView?.name}</b>? This action cannot be undone.
            </ConfirmDialog>
        </Flex>
    )
}
