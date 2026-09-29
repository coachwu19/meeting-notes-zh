import { useQuery } from "@tanstack/react-query";
import { useAuth } from "./useAuth";

export interface CurrentUser {
	id: number;
	username: string;
	display_name: string;
	is_admin: boolean;
}

// TOP: the signed-in user. Admin-only settings are hidden unless is_admin is true;
// the server enforces the same rule, this only keeps the UI honest.
export function useCurrentUser() {
	const { token, getAuthHeaders } = useAuth();

	const query = useQuery({
		queryKey: ["currentUser", token],
		queryFn: async () => {
			const res = await fetch("/api/v1/auth/me", { headers: getAuthHeaders() });
			if (!res.ok) throw new Error("Failed to load current user");
			return (await res.json()) as CurrentUser;
		},
		enabled: !!token,
		staleTime: 5 * 60 * 1000,
	});

	return {
		user: query.data,
		isAdmin: query.data?.is_admin ?? false,
		isLoading: query.isLoading,
	};
}
