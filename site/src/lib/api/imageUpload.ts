import { pb } from './client';
import type { SystemS3Option } from './admin';

export type ImageUploadProvider = 'local' | 's3' | 'chevereto';

export interface ImageUploadSettings {
    provider: ImageUploadProvider;
    local: {
        path: string;
    };
    s3: {
        /** 'custom': the fields below; 'system': the admin-managed service system_id. */
        source: 'custom' | 'system';
        system_id: string;
        bucket: string;
        region: string;
        endpoint: string;
        access_key: string;
        secret: string;
        force_path_style: boolean;
        /** Bucket folder for images; empty is the bucket root. */
        prefix: string;
        /** Public base URL of the bucket root (CDN / custom domain); images are then loaded from there directly. */
        public_url: string;
    };
    chevereto: {
        domain: string;
        api_key: string;
        album_id: string;
    };
    /** System S3 services offered for images, with this user's folder on each (response only). */
    system_s3_options?: SystemS3Option[];
}

export const defaultImageUploadSettings: ImageUploadSettings = {
    provider: 'local',
    local: {
        path: ''
    },
    s3: {
        source: 'custom',
        system_id: '',
        bucket: '',
        region: '',
        endpoint: '',
        access_key: '',
        secret: '',
        force_path_style: false,
        prefix: '',
        public_url: ''
    },
    chevereto: {
        domain: '',
        api_key: '',
        album_id: ''
    }
};

export async function getImageUploadSettings(): Promise<ImageUploadSettings> {
    try {
        const response = await fetch('/api/v1/image-upload/settings', {
            headers: {
                'Authorization': `Bearer ${pb.authStore.token}`
            }
        });

        if (!response.ok) {
            throw new Error('Failed to get image upload settings');
        }

        return await response.json();
    } catch (error) {
        console.error('Error fetching image upload settings:', error);
        return structuredClone(defaultImageUploadSettings);
    }
}

export async function saveImageUploadSettings(settings: ImageUploadSettings): Promise<{ success: boolean; settings?: ImageUploadSettings }> {
    const response = await fetch('/api/v1/image-upload/settings', {
        method: 'PUT',
        headers: {
            'Authorization': `Bearer ${pb.authStore.token}`,
            'Content-Type': 'application/json'
        },
        body: JSON.stringify(settings)
    });

    if (!response.ok) {
        const data = await response.json().catch(() => ({}));
        throw new Error(data.message || 'Failed to save image upload settings');
    }

    return await response.json();
}

export async function testCheveretoConnection(domain: string, apiKey: string): Promise<{ success: boolean; message: string }> {
    const response = await fetch('/api/v1/chevereto/test', {
        method: 'POST',
        headers: {
            'Authorization': `Bearer ${pb.authStore.token}`,
            'Content-Type': 'application/json'
        },
        body: JSON.stringify({ domain, api_key: apiKey })
    });

    if (!response.ok) {
        const data = await response.json().catch(() => ({}));
        throw new Error(data.message || 'Failed to test Chevereto connection');
    }

    return await response.json();
}