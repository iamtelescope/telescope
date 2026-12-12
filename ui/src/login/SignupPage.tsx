import { Alert, Button, TextInput, Text } from '@gravity-ui/uikit'

import { AuthLayout } from './AuthLayout'
import { T } from './tokens'

/**
 * Keep in step with `minPasswordLen` in server/internal/auth/handlers.go. The
 * server is the one that enforces it; this only saves a round-trip.
 */
const MIN_PASSWORD_LENGTH = 8

/**
 * The first-run page that creates the admin account, prerendered alongside the
 * login page so the very first screen an operator sees matches the one they
 * land on straight after. See LoginPage for how the Go template actions get
 * here.
 */
export function SignupPage() {
    return (
        <AuthLayout heading="Create admin account">
            {T.ifError}
            <Alert theme="danger" message={T.error} />
            {T.end}

            <form action={`${T.base}/signup`} method="post" data-qa="signup-form" className="login-form">
                <input type="hidden" name="_csrf" value={T.csrf} />

                <div className="login-field">
                    <Text variant="subheader-1">Username</Text>
                    <TextInput
                        name="username"
                        size="l"
                        autoComplete="username"
                        defaultValue={T.username}
                        controlProps={{ required: true }}
                    />
                </div>

                <div className="login-field">
                    <Text variant="subheader-1">Password</Text>
                    <TextInput
                        name="password"
                        type="password"
                        size="l"
                        autoComplete="new-password"
                        controlProps={{ required: true, minLength: MIN_PASSWORD_LENGTH }}
                    />
                </div>

                <Button view="action" size="l" type="submit" width="max" qa="signup-submit">
                    Create
                </Button>
            </form>
        </AuthLayout>
    )
}
