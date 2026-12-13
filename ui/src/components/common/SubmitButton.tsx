import type { ReactNode } from 'react'
import { Button, Spin } from '@gravity-ui/uikit'
import type { ButtonProps, QAProps } from '@gravity-ui/uikit'

import styles from './SubmitButton.module.css'

/*
 * An explicit subset rather than `extends ButtonProps`: ButtonProps is a union
 * of the link and button forms, and spreading it through defeats the
 * discrimination -- TypeScript can no longer tell which half it is holding. A
 * submit is never a link, so only the button half is offered.
 */
interface SubmitButtonProps extends QAProps {
    view?: ButtonProps['view']
    size?: ButtonProps['size']
    width?: ButtonProps['width']
    type?: 'button' | 'submit'
    disabled?: boolean
    onClick?: () => void
    /** Disables the button AND swaps `icon` for a spinner. */
    loading?: boolean
    /** Shown when idle; replaced by the spinner while loading. */
    icon: ReactNode
    /** Which side the icon sits on. 'start' for a commit, 'end' to advance. */
    iconSide?: 'start' | 'end'
    children: ReactNode
}

/**
 * A button for an action that takes a moment, with a spinner that actually
 * appears.
 *
 * Gravity's `loading` prop only DISABLES the button -- it draws nothing -- so
 * every form that used it looked inert while its request was in flight. This
 * had been hand-rolled in five places before it became a component; the point
 * is that the next form gets it right without knowing that.
 *
 * The spinner is sized to the glyph it replaces so the button cannot twitch as
 * the two swap, and takes `currentColor` so it works on any button view.
 */
export function SubmitButton({
    view,
    size,
    width,
    type,
    disabled,
    qa,
    onClick,
    loading,
    icon,
    iconSide = 'start',
    children,
}: SubmitButtonProps) {
    return (
        <Button
            view={view}
            size={size}
            width={width}
            type={type}
            qa={qa}
            onClick={onClick}
            disabled={disabled || loading}
        >
            <Button.Icon side={iconSide}>{loading ? <Spin size="xs" className={styles.spin} /> : icon}</Button.Icon>
            {children}
        </Button>
    )
}
