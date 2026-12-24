import type { ReactNode } from 'react'
import { Dialog } from '@gravity-ui/uikit'

import styles from './ConfirmDialog.module.css'

interface ConfirmDialogProps {
    open: boolean
    caption: string
    /** Consequence of confirming, stated plainly. */
    children: ReactNode
    confirmText?: string
    /** Off for an action that takes nothing away: the button is then a usual one. */
    danger?: boolean
    loading?: boolean
    onConfirm: () => void
    onClose: () => void
}

/*
 * Marks are fixed, not per-caller: there is only ever one confirm dialog open,
 * and a test that has just pressed Delete wants "the confirm button", not one
 * named after the thing being deleted.
 */
const qa = {
    dialog: 'confirm-dialog',
    confirm: 'confirm-dialog-confirm',
    cancel: 'confirm-dialog-cancel',
}

// Destructive confirmation, unless `danger` is off. Gravity's Dialog.Footer `preset="danger"` is a
// visual no-op (getButtonView returns 'action' for every preset and no CSS
// ships for the preset class), so the apply button is reddened via a token
// override scoped from the dialog's own className -- see ConfirmDialog.module.css.
export function ConfirmDialog({
    open,
    caption,
    children,
    confirmText = 'Delete',
    danger = true,
    loading,
    onConfirm,
    onClose,
}: ConfirmDialogProps) {
    return (
        <Dialog
            open={open}
            onOpenChange={(next) => !next && onClose()}
            maxWidth="s"
            fullWidth
            className={danger ? styles.dangerDialog : undefined}
            qa={qa.dialog}
        >
            <Dialog.Header caption={caption} />
            <Dialog.Body>{children}</Dialog.Body>
            <Dialog.Footer
                preset={danger ? 'danger' : 'default'}
                loading={loading}
                textButtonApply={confirmText}
                textButtonCancel="Cancel"
                onClickButtonApply={onConfirm}
                onClickButtonCancel={onClose}
                propsButtonApply={{ qa: qa.confirm }}
                propsButtonCancel={{ qa: qa.cancel }}
            />
        </Dialog>
    )
}
