import { Link, Text } from '@gravity-ui/uikit'

import { AuthLayout } from './AuthLayout'
import { T } from './tokens'

/**
 * Shown when /signup is reached after the first user exists. Its only Go
 * template action is the base path, which every server-relative URL on the auth
 * pages needs — see ./tokens.
 */
export function SignupDisabledPage() {
    return (
        <AuthLayout heading="Signup is disabled">
            <Text variant="body-1" color="secondary">
                The first user has already been created. Ask an administrator to add new accounts, or{' '}
                <Link href={`${T.base}/login`}>sign in</Link> if you already have one.
            </Text>
        </AuthLayout>
    )
}
