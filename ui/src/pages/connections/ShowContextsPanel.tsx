import { Alert, Button, Flex, Text } from '@gravity-ui/uikit'
import { ListUl } from '@gravity-ui/icons'

interface ShowContextsPanelProps {
    loading: boolean
    error: string
    onShow: () => void
}

/** The action of the kubeconfig mode, where one test cannot speak for many clusters. */
export function ShowContextsPanel({ loading, error, onShow }: ShowContextsPanelProps) {
    return (
        <Flex direction="column" gap="spacing-3">
            <Flex justifyContent="flex-end" alignItems="center" gap="spacing-3">
                <Text variant="body-1" color="secondary">
                    Reads the kubeconfig and applies the filter. No cluster is asked.
                </Text>
                <Button view="outlined" qa="connection-show-contexts" onClick={onShow} loading={loading}>
                    <Button.Icon>
                        <ListUl />
                    </Button.Icon>
                    Show contexts
                </Button>
            </Flex>
            {error && (
                <Alert
                    qa="connection-contexts-error"
                    theme="danger"
                    title="The contexts could not be read"
                    message={error}
                />
            )}
        </Flex>
    )
}
