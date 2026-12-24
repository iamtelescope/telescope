import { Button, Icon, type ButtonSize } from '@gravity-ui/uikit'
import { ArrowsRotateRight } from '@gravity-ui/icons'

interface RefreshButtonProps {
    onClick?: () => void
    loading?: boolean
    disabled?: boolean
    size?: ButtonSize
    qa?: string
}

/** Asks for the same data again; what is on the screen stays until the answer. */
export function RefreshButton({ onClick, loading, disabled, size, qa }: RefreshButtonProps) {
    return (
        <Button view="outlined" size={size} loading={loading} disabled={disabled} onClick={onClick} qa={qa}>
            <Button.Icon>
                <Icon data={ArrowsRotateRight} size={14} />
            </Button.Icon>
            Refresh
        </Button>
    )
}
