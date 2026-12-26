import {useEffect, useRef} from 'react';
import {useNavigate, useSearchParams} from 'react-router-dom';
import {oidcLogin} from '@/api/auth.ts';
import {toast} from 'sonner';

const OIDCCallback = () => {
    const navigate = useNavigate();
    const [searchParams] = useSearchParams();
    const handledRef = useRef(false);

    useEffect(() => {
        // Guard against React 19 StrictMode double-invoking single-use code/state exchange.
        if (handledRef.current) return;
        handledRef.current = true;

        const handleCallback = async () => {
            const error = searchParams.get('error');
            if (error) {
                const errorDescription = searchParams.get('error_description');
                toast.error(errorDescription || `认证失败: ${error}`);
                navigate('/login', {replace: true});
                return;
            }

            const code = searchParams.get('code');
            const state = searchParams.get('state');

            if (!code || !state) {
                toast.error('缺少认证参数');
                navigate('/login', {replace: true});
                return;
            }

            try {
                const response = await oidcLogin(code, state);
                localStorage.setItem('token', response.token);
                localStorage.setItem('username', response.username);

                toast.success('登录成功');
                navigate('/', {replace: true});
            } catch (err: unknown) {
                const message = err instanceof Error ? err.message : 'OIDC 认证失败';
                toast.error(message || 'OIDC 认证失败');
                navigate('/login', {replace: true});
            }
        };

        void handleCallback();
    }, [searchParams, navigate]);

    return (
        <div className="min-h-screen flex items-center justify-center">
            <div className="text-center">
                <div className="text-lg mb-2">正在处理 OIDC 认证...</div>
                <div className="text-sm text-gray-500">请稍候</div>
            </div>
        </div>
    );
};

export default OIDCCallback;
