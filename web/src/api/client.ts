// Fetch API 客户端

const BASE_URL = '/api';

interface RequestOptions extends RequestInit {
    params?: Record<string, string | number | boolean | undefined | null>;
}

class ApiClient {
    private readonly baseURL: string;

    constructor(baseURL: string) {
        this.baseURL = baseURL;
    }

    private buildURL(path: string, params?: Record<string, string | number | boolean | undefined | null>): string {
        const url = new URL(this.baseURL + path, window.location.origin);

        if (params) {
            Object.entries(params).forEach(([key, value]) => {
                if (value !== undefined && value !== null && value !== '') {
                    url.searchParams.append(key, String(value));
                }
            });
        }

        return url.toString();
    }

    private async request<T>(
        path: string,
        options: RequestOptions = {}
    ): Promise<T> {
        const {params, ...fetchOptions} = options;

        const url = this.buildURL(path, params);

        // 获取 token
        const token = localStorage.getItem('token');

        const headers: HeadersInit = {
            ...(fetchOptions.body !== undefined && { 'Content-Type': 'application/json' }),
            ...(token && { Authorization: `Bearer ${token}` }),
            ...fetchOptions.headers,
        };

        try {
            const response = await fetch(url, {
                ...fetchOptions,
                headers,
            });

            // 处理未授权（OIDC 回调与登录请求本身不执行整页跳转，以便页面展示错误提示）
            const isAuthEndpoint = path.startsWith('/auth/oidc/callback') || path === '/login';
            if (response.status === 401 && !isAuthEndpoint) {
                localStorage.removeItem('token');
                localStorage.removeItem('username');

                if (typeof window !== 'undefined') {
                    window.location.href = '/login';
                }
                throw new Error('未授权，请重新登录');
            }

            // 处理错误响应
            if (!response.ok) {
                const errorText = await response.text();
                let message = errorText;
                try {
                    const parsed = JSON.parse(errorText) as { error?: string; message?: string };
                    if (parsed.error || parsed.message) {
                        message = parsed.error || parsed.message || errorText;
                    }
                } catch {
                    // Keep raw text when response is not JSON.
                }
                throw new Error(message || `HTTP ${response.status}: ${response.statusText}`);
            }

            if (response.status === 204) {
                return undefined as T;
            }
            const text = await response.text();
            if (!text) {
                return undefined as T;
            }
            return JSON.parse(text) as T;
        } catch (error) {
            console.error('API 请求失败:', error);
            throw error;
        }
    }

    async get<T>(path: string, options?: RequestOptions): Promise<T> {
        return this.request<T>(path, {...options, method: 'GET'});
    }

    async post<T>(path: string, data?: unknown, options?: RequestOptions): Promise<T> {
        return this.request<T>(path, {
            ...options,
            method: 'POST',
            body: JSON.stringify(data),
        });
    }

    async put<T>(path: string, data?: unknown, options?: RequestOptions): Promise<T> {
        return this.request<T>(path, {
            ...options,
            method: 'PUT',
            body: JSON.stringify(data),
        });
    }

    async delete<T>(path: string, options?: RequestOptions): Promise<T> {
        return this.request<T>(path, {...options, method: 'DELETE'});
    }
}

const apiClient = new ApiClient(BASE_URL);

export default apiClient;
