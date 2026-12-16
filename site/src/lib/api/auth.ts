import { pb, type User } from './client';

export interface LoginCredentials {
	usernameOrEmail: string;
	password: string;
}

export interface RegisterData {
	username: string;
	email: string;
	password: string;
	passwordConfirm: string;
}

/**
 * Login with username/email and password
 */
export async function login(credentials: LoginCredentials) {
	try {
		const response = await fetch('/api/v1/auth/login', {
			method: 'POST',
			headers: {
				'Content-Type': 'application/json'
			},
			body: JSON.stringify(credentials)
		});

		const data = await response.json();
		if (!response.ok) {
			return {
				success: false,
				error: data?.message || 'Login failed'
			};
		}

		if (data?.token && data?.record) {
			pb.authStore.save(data.token, data.record);
		}

		return { success: true, data };
	} catch (error: any) {
		return {
			success: false,
			error: error.message || 'Login failed'
		};
	}
}

/**
 * Register a new user
 */
export async function register(data: RegisterData) {
	try {
		const response = await fetch('/api/v1/auth/register', {
			method: 'POST',
			headers: {
				'Content-Type': 'application/json'
			},
			body: JSON.stringify(data)
		});

		const result = await response.json();
		if (!response.ok) {
			return {
				success: false,
				error: result?.message || 'Registration failed'
			};
		}

		// Auto-login after registration
		await login({
			usernameOrEmail: data.username,
			password: data.password
		});
		return { success: true, data: result };
	} catch (error: any) {
		return {
			success: false,
			error: error.message || 'Registration failed'
		};
	}
}

/** What the sign-in page offers on this installation. */
export interface AuthConfig {
	/** Whether anyone may create an account with a password. */
	registration: boolean;
	passwordLogin: 'all' | 'admin';
	oidc: { enabled: boolean; name?: string };
}

/** Where the browser goes to sign in through the identity provider. */
export const oidcLoginUrl = '/api/v1/auth/oidc/login';

/**
 * Ask the server what the sign-in page should offer. Servers without the
 * endpoint, and any failure, mean the classic page: password sign-in and
 * open registration.
 */
export async function fetchAuthConfig(): Promise<AuthConfig> {
	const fallback: AuthConfig = { registration: true, passwordLogin: 'all', oidc: { enabled: false } };
	try {
		const response = await fetch('/api/v1/auth/config');
		if (!response.ok) return fallback;
		const data = await response.json();
		return {
			registration: data?.registration !== false,
			passwordLogin: data?.passwordLogin === 'admin' ? 'admin' : 'all',
			oidc: { enabled: data?.oidc?.enabled === true, name: data?.oidc?.name || undefined }
		};
	} catch {
		return fallback;
	}
}

/**
 * Collect the session after coming back from the identity provider. The
 * server recognises this browser by a cookie scripts cannot read, so there
 * is nothing to send.
 */
export async function completeOidcLogin() {
	try {
		const response = await fetch('/api/v1/auth/oidc/exchange', {
			method: 'POST',
			credentials: 'same-origin'
		});
		const data = await response.json();
		if (!response.ok || !data?.token || !data?.record) {
			return { success: false, error: data?.message as string | undefined };
		}
		pb.authStore.save(data.token, data.record);
		return { success: true };
	} catch {
		return { success: false, error: undefined };
	}
}

/**
 * Logout current user. The server is told first so the sign-out is audited;
 * the local session is cleared regardless of whether that call succeeds.
 */
export async function logout() {
	const token = pb.authStore.token;
	if (token) {
		try {
			await fetch('/api/v1/auth/logout', {
				method: 'POST',
				headers: { Authorization: `Bearer ${token}` }
			});
		} catch {
			// Offline or server gone: signing out locally still works.
		}
	}
	pb.authStore.clear();
}

/**
 * Refresh the signed-in account (including its role) from the server and
 * keep the stored copy in sync. Returns null when signed out.
 */
export async function fetchCurrentUser(): Promise<User | null> {
	if (!pb.authStore.token) return null;
	const response = await fetch('/api/v1/auth/me', {
		headers: { Authorization: `Bearer ${pb.authStore.token}` }
	});
	if (!response.ok) return null;
	const user = (await response.json()) as User;
	if (pb.authStore.token) pb.authStore.save(pb.authStore.token, user);
	return user;
}

/**
 * Check if user is authenticated
 */
export function isLoggedIn(): boolean {
	return pb.authStore.isValid;
}

/**
 * Get current user
 */
export function getCurrentUser() {
	return pb.authStore.model;
}
