import { Component, type ErrorInfo, type ReactNode } from 'react'
import { Button, Flex, Text } from '@gravity-ui/uikit'

interface Props {
    children: ReactNode
}

interface State {
    error: Error | null
}

// Without this, anything that throws above the router -- or in any page under
// it -- yields a blank white document with no message and no recovery.
export class ErrorBoundary extends Component<Props, State> {
    state: State = { error: null }

    static getDerivedStateFromError(error: Error): State {
        return { error }
    }

    componentDidCatch(error: Error, info: ErrorInfo) {
        console.error('Unhandled error in Telescope UI', error, info.componentStack)
    }

    render() {
        const { error } = this.state
        if (!error) {
            return this.props.children
        }

        return (
            <Flex direction="column" gap="spacing-4" alignItems="center" justifyContent="center" height="100vh">
                <Text variant="header-1">Something went wrong</Text>
                <Text variant="body-1" color="secondary">
                    {error.message}
                </Text>
                <Button view="action" size="l" onClick={() => window.location.reload()}>
                    Reload
                </Button>
            </Flex>
        )
    }
}
