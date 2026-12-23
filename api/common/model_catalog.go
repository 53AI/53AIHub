package common

// KmModelsJSON 模型目录配置JSON常量
const KmModelsJSON = `{
    "platforms": [
        {
            "platform_name": "硅基流动",
            "platform_id": "siliconflow",
            "channel_type": 44,
            "can_multiple": false,
            "categories": [
                {
                    "model_type": 1,
                    "models": [
                        {
                            "model_id": "deepseek-ai/DeepSeek-V4.1-Flash",
                            "model_name": "DeepSeek-V4.1-Flash",
                            "deep_thinking": true,
                            "vision": true
                        },
                        {
                            "model_id": "deepseek-ai/DeepSeek-V4-Pro",
                            "model_name": "DeepSeek-V4-Pro",
                            "deep_thinking": false
                        },
                        {
                            "model_id": "zai-org/GLM-5.2",
                            "model_name": "GLM-5.2",
                            "deep_thinking": false
                        },
                        {
                            "model_id": "moonshotai/Kimi-K2.7-Code",
                            "model_name": "Kimi-K2.7-Code",
                            "deep_thinking": false
                        },
                        {
                            "model_id": "Qwen/Qwen3.6-35B-A3B",
                            "model_name": "Qwen3.6-35B-A3B",
                            "deep_thinking": false
                        },
                        {
                            "model_id": "Qwen/Qwen3-VL-32B-Instruct",
                            "model_name": "Qwen3-VL-32B-Instruct",
                            "deep_thinking": false,
                            "vision": true
                        },
                        {
                            "model_id": "Qwen/Qwen3-Coder-30B-A3B-Instruct",
                            "model_name": "Qwen3-Coder-30B-A3B-Instruct",
                            "deep_thinking": false
                        },
                        {
                            "model_id": "MiniMaxAI/MiniMax-M2.5",
                            "model_name": "MiniMax-M2.5",
                            "deep_thinking": false
                        },
                        {
                            "model_id": "Qwen/Qwen3-8B",
                            "model_name": "Qwen/Qwen3-8B",
                            "deep_thinking": false
                        },
                        {
                            "model_id": "Qwen/Qwen2.5-7B-Instruct",
                            "model_name": "Qwen/Qwen2.5-7B-Instruct",
                            "deep_thinking": false
                        },
                        {
                            "model_id": "zai-org/GLM-5.3",
                            "model_name": "GLM-5.3",
                            "deep_thinking": true
                        },
                        {
                            "model_id": "moonshotai/Kimi-K3",
                            "model_name": "Kimi-K3",
                            "deep_thinking": true,
                            "vision": true
                        },
                        {
                            "model_id": "MiniMaxAI/MiniMax-M3",
                            "model_name": "MiniMax-M3",
                            "deep_thinking": false
                        }
                    ]
                },
                {
                    "model_type": 2,
                    "models": [
                        {
                            "model_id": "Qwen/Qwen3-Embedding-8B",
                            "model_name": "Qwen/Qwen3-Embedding-8B",
                            "dimensions": 2560,
                            "max_tokens": 8192
                        },
                        {
                            "model_id": "Qwen/Qwen3-Embedding-4B",
                            "model_name": "Qwen/Qwen3-Embedding-4B",
                            "dimensions": 2560,
                            "max_tokens": 8192
                        },
                        {
                            "model_id": "Qwen/Qwen3-Embedding-0.6B",
                            "model_name": "Qwen/Qwen3-Embedding-0.6B",
                            "dimensions": 1024,
                            "max_tokens": 8192
                        },
                        {
                            "model_id": "BAAI/bge-m3",
                            "model_name": "BAAI/bge-m3",
                            "dimensions": 1024,
                            "max_tokens": 8192
                        },
                        {
                            "model_id": "Pro/BAAI/bge-m3",
                            "model_name": "Pro/BAAI/bge-m3",
                            "dimensions": 1024,
                            "max_tokens": 8192
                        }
                    ]
                },
                {
                    "model_type": 3,
                    "models": [
                        {
                            "model_id": "Qwen/Qwen3-Reranker-8B",
                            "model_name": "Qwen3-Reranker-8B"
                        },
                        {
                            "model_id": "Qwen/Qwen3-Reranker-4B",
                            "model_name": "Qwen3-Reranker-4B"
                        },
                        {
                            "model_id": "Qwen/Qwen3-Reranker-0.6B",
                            "model_name": "Qwen3-Reranker-0.6B"
                        },
                        {
                            "model_id": "BAAI/bge-reranker-v2-m3",
                            "model_name": "bge-reranker-v2-m3"
                        },
                        {
                            "model_id": "Pro/BAAI/bge-reranker-v2-m3",
                            "model_name": "Pro/bge-reranker-v2-m3"
                        }
                    ]
                }
            ]
        },
        {
            "platform_name": "DeepSeek",
            "platform_id": "deepseek",
            "channel_type": 36,
            "can_multiple": false,
            "categories": [
                {
                    "model_type": 1,
                    "models": [
                        {
                            "model_id": "deepseek-flash",
                            "model_name": "DeepSeek-V4.1-Flash",
                            "deep_thinking": true,
                            "vision": true,
                            "upstream_api_format": "responses",
                            "enabled_tools": ["function"]
                        },
                        {
                            "model_id": "deepseek-v4-pro",
                            "model_name": "DeepSeek-V4-Pro",
                            "deep_thinking": false,
                            "upstream_api_format": "responses",
                            "enabled_tools": ["function"]
                        }
                    ]
                }
            ]
        },
        {
            "platform_name": "Azure OpenAI",
            "platform_id": "azure_openai",
            "channel_type": 3,
            "can_multiple": true,
            "categories": [
                {
                    "model_type": 1,
                    "models": [
                        {
                            "model_id": "gpt-6.1-sol",
                            "model_name": "GPT-6.1 Sol",
                            "model_version": "2026-09-29",
                            "deep_thinking": true,
                            "vision": true,
                            "enabled_tools": ["function", "web_search"],
                            "upstream_api_format": "responses",
                            "supported_api_formats": ["responses", "chat_completions"]
                        },
                        {
                            "model_id": "gpt-6-astra",
                            "model_name": "GPT-6 Astra",
                            "model_version": "2026-09-03",
                            "deep_thinking": true,
                            "vision": true,
                            "enabled_tools": ["function", "web_search"],
                            "upstream_api_format": "responses",
                            "supported_api_formats": ["responses", "chat_completions"]
                        },
                        {
                            "model_id": "gpt-6-sol",
                            "model_name": "GPT-6 Sol",
                            "model_version": "2026-09-22",
                            "deep_thinking": true,
                            "vision": true,
                            "enabled_tools": ["function", "web_search"],
                            "upstream_api_format": "responses",
                            "supported_api_formats": ["responses", "chat_completions"]
                        },
                        {
                            "model_id": "gpt-6-luna",
                            "model_name": "GPT-6 Luna",
                            "model_version": "2026-09-22",
                            "deep_thinking": true,
                            "vision": true,
                            "enabled_tools": ["function", "web_search"],
                            "upstream_api_format": "responses",
                            "supported_api_formats": ["responses", "chat_completions"]
                        },
                        {
                            "model_id": "gpt-5.6-sol",
                            "model_name": "GPT-5.6 Sol",
                            "model_version": "2026-07-09",
                            "deep_thinking": true,
                            "vision": true,
                            "enabled_tools": ["function", "web_search"],
                            "upstream_api_format": "responses",
                            "supported_api_formats": ["responses", "chat_completions"]
                        },
                        {
                            "model_id": "gpt-5.6-terra",
                            "model_name": "GPT-5.6 Terra",
                            "model_version": "2026-07-09",
                            "deep_thinking": true,
                            "vision": true,
                            "enabled_tools": ["function", "web_search"],
                            "upstream_api_format": "responses",
                            "supported_api_formats": ["responses", "chat_completions"]
                        },
                        {
                            "model_id": "gpt-5.6-luna",
                            "model_name": "GPT-5.6 Luna",
                            "model_version": "2026-07-09",
                            "deep_thinking": true,
                            "vision": true,
                            "enabled_tools": ["function", "web_search"],
                            "upstream_api_format": "responses",
                            "supported_api_formats": ["responses", "chat_completions"]
                        },
                        {
                            "model_id": "gpt-5.5",
                            "model_name": "GPT-5.5",
                            "deep_thinking": true,
                            "vision": true,
                            "enabled_tools": ["function", "web_search"],
                            "upstream_api_format": "responses",
                            "supported_api_formats": ["responses", "chat_completions"]
                        },
                        {
                            "model_id": "gpt-5.4",
                            "model_name": "GPT-5.4",
                            "deep_thinking": true,
                            "vision": true,
                            "enabled_tools": ["function", "web_search"],
                            "upstream_api_format": "responses",
                            "supported_api_formats": ["responses", "chat_completions"]
                        },
                        {
                            "model_id": "gpt-5.4-mini",
                            "model_name": "GPT-5.4 mini",
                            "deep_thinking": true,
                            "vision": true,
                            "enabled_tools": ["function", "web_search"],
                            "upstream_api_format": "responses",
                            "supported_api_formats": ["responses", "chat_completions"]
                        },
                        {
                            "model_id": "gpt-5.4-nano",
                            "model_name": "GPT-5.4 nano",
                            "deep_thinking": true,
                            "vision": true,
                            "enabled_tools": ["function", "web_search"],
                            "upstream_api_format": "responses",
                            "supported_api_formats": ["responses", "chat_completions"]
                        },
                        {
                            "model_id": "gpt-5.4-pro",
                            "model_name": "GPT-5.4 Pro",
                            "deep_thinking": true,
                            "vision": true,
                            "enabled_tools": ["function", "web_search"],
                            "upstream_api_format": "responses",
                            "supported_api_formats": ["responses"]
                        },
                        {
                            "model_id": "gpt-5.3-codex",
                            "model_name": "GPT-5.3 Codex",
                            "deep_thinking": true,
                            "vision": true,
                            "enabled_tools": ["function", "web_search"],
                            "upstream_api_format": "responses",
                            "supported_api_formats": ["responses"]
                        },
                        {
                            "model_id": "gpt-5.2",
                            "model_name": "GPT-5.2",
                            "deep_thinking": true,
                            "vision": true,
                            "enabled_tools": ["function", "web_search"],
                            "upstream_api_format": "responses",
                            "supported_api_formats": ["responses", "chat_completions"]
                        },
                        {
                            "model_id": "gpt-5.2-codex",
                            "model_name": "GPT-5.2 Codex",
                            "deep_thinking": true,
                            "vision": true,
                            "enabled_tools": ["function", "web_search"],
                            "upstream_api_format": "responses",
                            "supported_api_formats": ["responses"]
                        },
                        {
                            "model_id": "gpt-5.1",
                            "model_name": "GPT-5.1",
                            "deep_thinking": true,
                            "vision": true,
                            "enabled_tools": ["function", "web_search"],
                            "upstream_api_format": "responses",
                            "supported_api_formats": ["responses", "chat_completions"]
                        },
                        {
                            "model_id": "gpt-5.1-codex",
                            "model_name": "GPT-5.1 Codex",
                            "deep_thinking": true,
                            "vision": true,
                            "enabled_tools": ["function", "web_search"],
                            "upstream_api_format": "responses",
                            "supported_api_formats": ["responses"]
                        },
                        {
                            "model_id": "gpt-5.1-codex-mini",
                            "model_name": "GPT-5.1 Codex mini",
                            "deep_thinking": true,
                            "vision": true,
                            "enabled_tools": ["function", "web_search"],
                            "upstream_api_format": "responses",
                            "supported_api_formats": ["responses"]
                        },
                        {
                            "model_id": "gpt-5.1-codex-max",
                            "model_name": "GPT-5.1 Codex Max",
                            "deep_thinking": true,
                            "vision": true,
                            "enabled_tools": ["function", "web_search"],
                            "upstream_api_format": "responses",
                            "supported_api_formats": ["responses"]
                        },
                        {
                            "model_id": "gpt-5",
                            "model_name": "GPT-5",
                            "deep_thinking": true,
                            "vision": true,
                            "enabled_tools": ["function", "web_search"],
                            "upstream_api_format": "responses",
                            "supported_api_formats": ["responses", "chat_completions"]
                        },
                        {
                            "model_id": "gpt-5-mini",
                            "model_name": "GPT-5 mini",
                            "deep_thinking": true,
                            "vision": true,
                            "enabled_tools": ["function", "web_search"],
                            "upstream_api_format": "responses",
                            "supported_api_formats": ["responses", "chat_completions"]
                        },
                        {
                            "model_id": "gpt-5-nano",
                            "model_name": "GPT-5 nano",
                            "deep_thinking": true,
                            "vision": true,
                            "enabled_tools": ["function", "web_search"],
                            "upstream_api_format": "responses",
                            "supported_api_formats": ["responses", "chat_completions"]
                        },
                        {
                            "model_id": "gpt-5-codex",
                            "model_name": "GPT-5 Codex",
                            "deep_thinking": true,
                            "vision": true,
                            "enabled_tools": ["function", "web_search"],
                            "upstream_api_format": "responses",
                            "supported_api_formats": ["responses"]
                        },
                        {
                            "model_id": "gpt-chat-latest",
                            "model_name": "GPT Chat Latest",
                            "model_version": "2026-08-06",
                            "preview": true,
                            "enabled_tools": ["function", "web_search"],
                            "upstream_api_format": "responses",
                            "supported_api_formats": ["responses", "chat_completions"]
                        },
                        {
                            "model_id": "gpt-oss-120b",
                            "model_name": "GPT-OSS 120B",
                            "preview": true,
                            "enabled_tools": ["function"],
                            "upstream_api_format": "chat_completions",
                            "supported_api_formats": ["chat_completions"]
                        },
                        {
                            "model_id": "gpt-oss-20b",
                            "model_name": "GPT-OSS 20B",
                            "preview": true,
                            "enabled_tools": ["function"],
                            "upstream_api_format": "chat_completions",
                            "supported_api_formats": ["chat_completions"]
                        },
                        {
                            "model_id": "o3",
                            "model_name": "o3",
                            "deep_thinking": true,
                            "vision": true,
                            "enabled_tools": ["function", "web_search"],
                            "upstream_api_format": "responses",
                            "supported_api_formats": ["responses", "chat_completions"]
                        },
                        {
                            "model_id": "o4-mini",
                            "model_name": "o4-mini",
                            "deep_thinking": true,
                            "vision": true,
                            "enabled_tools": ["function", "web_search"],
                            "upstream_api_format": "responses",
                            "supported_api_formats": ["responses", "chat_completions"]
                        },
                        {
                            "model_id": "o3-pro",
                            "model_name": "o3-pro",
                            "deep_thinking": true,
                            "vision": true,
                            "enabled_tools": ["function", "web_search"],
                            "upstream_api_format": "responses",
                            "supported_api_formats": ["responses"]
                        },
                        {
                            "model_id": "codex-mini",
                            "model_name": "Codex mini",
                            "deep_thinking": true,
                            "vision": true,
                            "enabled_tools": ["function", "web_search"],
                            "upstream_api_format": "responses",
                            "supported_api_formats": ["responses"]
                        },
                        {
                            "model_id": "o3-mini",
                            "model_name": "o3-mini",
                            "deep_thinking": true,
                            "enabled_tools": ["function"],
                            "upstream_api_format": "chat_completions",
                            "supported_api_formats": ["chat_completions"]
                        },
                        {
                            "model_id": "o1",
                            "model_name": "o1",
                            "deep_thinking": true,
                            "vision": true,
                            "enabled_tools": ["function"],
                            "upstream_api_format": "chat_completions",
                            "supported_api_formats": ["chat_completions"]
                        },
                        {
                            "model_id": "o1-mini",
                            "model_name": "o1-mini",
                            "deep_thinking": true,
                            "enabled_tools": ["function"],
                            "upstream_api_format": "chat_completions",
                            "supported_api_formats": ["chat_completions"]
                        },
                        {
                            "model_id": "gpt-4o",
                            "model_name": "gpt-4o",
                            "deep_thinking": false,
                            "vision": true,
                            "enabled_tools": ["function", "web_search"],
                            "upstream_api_format": "responses",
                            "supported_api_formats": ["responses", "chat_completions"]
                        },
                        {
                            "model_id": "gpt-4o-mini",
                            "model_name": "GPT-4o-mini",
                            "deep_thinking": false,
                            "vision": true,
                            "enabled_tools": ["function", "web_search"],
                            "upstream_api_format": "responses",
                            "supported_api_formats": ["responses", "chat_completions"]
                        },
                        {
                            "model_id": "gpt-4.1",
                            "model_name": "GPT-4.1",
                            "deep_thinking": false,
                            "vision": true,
                            "enabled_tools": ["function", "web_search"],
                            "upstream_api_format": "responses",
                            "supported_api_formats": ["responses", "chat_completions"]
                        },
                        {
                            "model_id": "gpt-4.1-mini",
                            "model_name": "GPT-4.1 mini",
                            "vision": true,
                            "enabled_tools": ["function", "web_search"],
                            "upstream_api_format": "responses",
                            "supported_api_formats": ["responses", "chat_completions"]
                        },
                        {
                            "model_id": "gpt-4.1-nano",
                            "model_name": "GPT-4.1 nano",
                            "vision": true,
                            "enabled_tools": ["function", "web_search"],
                            "upstream_api_format": "responses",
                            "supported_api_formats": ["responses", "chat_completions"]
                        },
                        {
                            "model_id": "gpt-4",
                            "model_name": "gpt-4",
                            "deep_thinking": false,
                            "upstream_api_format": "chat_completions",
                            "supported_api_formats": ["chat_completions"]
                        },
                        {
                            "model_id": "gpt-6.3-astra",
                            "model_name": "GPT-6.3 Astra",
                            "model_version": "2026-12-11",
                            "deep_thinking": true,
                            "vision": true,
                            "enabled_tools": ["function", "web_search"],
                            "upstream_api_format": "responses",
                            "supported_api_formats": ["responses", "chat_completions"]
                        },
                        {
                            "model_id": "gpt-6.2-astra",
                            "model_name": "GPT-6.2 Astra",
                            "model_version": "2026-11-17",
                            "deep_thinking": true,
                            "vision": true,
                            "enabled_tools": ["function", "web_search"],
                            "upstream_api_format": "responses",
                            "supported_api_formats": ["responses", "chat_completions"]
                        },
                        {
                            "model_id": "gpt-6.2-sol",
                            "model_name": "GPT-6.2 Sol",
                            "model_version": "2026-11-17",
                            "deep_thinking": true,
                            "vision": true,
                            "enabled_tools": ["function", "web_search"],
                            "upstream_api_format": "responses",
                            "supported_api_formats": ["responses", "chat_completions"]
                        },
                        {
                            "model_id": "gpt-6.1-terra",
                            "model_name": "GPT-6.1 Terra",
                            "model_version": "2026-10-26",
                            "deep_thinking": true,
                            "vision": true,
                            "enabled_tools": ["function", "web_search"],
                            "upstream_api_format": "responses",
                            "supported_api_formats": ["responses", "chat_completions"]
                        },
                        {
                            "model_id": "gpt-5-pro",
                            "model_name": "GPT-5 Pro",
                            "model_version": "2025-10-06",
                            "deep_thinking": true,
                            "vision": true,
                            "enabled_tools": ["function", "web_search"],
                            "upstream_api_format": "responses",
                            "supported_api_formats": ["responses", "chat_completions"]
                        }
                    ]
                },
                {
                    "model_type": 2,
                    "models": [
                        {
                            "model_id": "text-embedding-3-small",
                            "model_name": "text-embedding-3-small",
                            "dimensions": 1536,
                            "max_tokens": 8191
                        },
                        {
                            "model_id": "text-embedding-3-large",
                            "model_name": "text-embedding-3-large",
                            "dimensions": 3072,
                            "max_tokens": 8191
                        },
                        {
                            "model_id": "text-embedding-ada-002",
                            "model_name": "text-embedding-ada-002",
                            "dimensions": 1536,
                            "max_tokens": 8191
                        }
                    ]
                }
            ]
        },
        {
            "platform_name": "OpenAI",
            "platform_id": "openai",
            "channel_type": 1,
            "can_multiple": true,
            "categories": [
                {
                    "model_type": 1,
                    "models": [
                        {
                            "model_id": "gpt-6-astra",
                            "model_name": "GPT-6 Astra",
                            "deep_thinking": true,
                            "vision": true,
                            "enabled_tools": ["function", "web_search"],
                            "upstream_api_format": "responses",
                            "supported_api_formats": ["responses", "chat_completions"]
                        },
                        {
                            "model_id": "gpt-6.1-sol",
                            "model_name": "GPT-6.1 Sol",
                            "deep_thinking": true,
                            "vision": true,
                            "enabled_tools": ["function", "web_search"],
                            "upstream_api_format": "responses",
                            "supported_api_formats": ["responses", "chat_completions"]
                        },
                        {
                            "model_id": "gpt-6-luna",
                            "model_name": "GPT-6 Luna",
                            "deep_thinking": true,
                            "vision": true,
                            "enabled_tools": ["function", "web_search"],
                            "upstream_api_format": "responses",
                            "supported_api_formats": ["responses", "chat_completions"]
                        },
                        {
                            "model_id": "gpt-5",
                            "model_name": "GPT-5",
                            "deep_thinking": true,
                            "vision": true
                        },
                        {
                            "model_id": "gpt-5-mini",
                            "model_name": "GPT-5-mini",
                            "deep_thinking": true,
                            "vision": true
                        },
                        {
                            "model_id": "gpt-5-nano",
                            "model_name": "GPT-5-nano",
                            "deep_thinking": true,
                            "vision": true
                        },
                        {
                            "model_id": "gpt-4o",
                            "model_name": "GPT-4o",
                            "deep_thinking": false,
                            "vision": true
                        },
                        {
                            "model_id": "gpt-4o-mini",
                            "model_name": "GPT-4o-mini",
                            "deep_thinking": false,
                            "vision": true
                        },
                        {
                            "model_id": "gpt-4.1",
                            "model_name": "GPT-4.1",
                            "deep_thinking": false
                        },
                        {
                            "model_id": "gpt-4.1-mini",
                            "model_name": "GPT-4.1-mini",
                            "deep_thinking": false
                        },
                        {
                            "model_id": "o3",
                            "model_name": "O3",
                            "deep_thinking": true
                        },
                        {
                            "model_id": "o4-mini",
                            "model_name": "O4-mini",
                            "deep_thinking": true
                        },
                        {
                            "model_id": "o1",
                            "model_name": "O1",
                            "deep_thinking": true
                        }
                    ]
                },
                {
                    "model_type": 2,
                    "models": [
                        {
                            "model_id": "text-embedding-3-small",
                            "model_name": "text-embedding-3-small",
                            "dimensions": 1536,
                            "max_tokens": 8191
                        },
                        {
                            "model_id": "text-embedding-3-large",
                            "model_name": "text-embedding-3-large",
                            "dimensions": 3072,
                            "max_tokens": 8191
                        }
                    ]
                }
            ]
        },
        {
            "platform_name": "阿里百炼",
            "platform_id": "alibaba_bailian",
            "channel_type": 17,
            "can_multiple": false,
            "categories": [
                {
                    "model_type": 1,
                    "models": [
                        {
                            "model_id": "qwen3.7-max",
                            "model_name": "Qwen3.7-Max",
                            "deep_thinking": false,
                            "upstream_api_format": "responses",
                            "enabled_tools": ["function", "web_search"]
                        },
                        {
                            "model_id": "qwen3.7-plus",
                            "model_name": "Qwen3.7-Plus",
                            "deep_thinking": false,
                            "vision": true,
                            "upstream_api_format": "responses",
                            "enabled_tools": ["function", "web_search"]
                        },
                        {
                            "model_id": "qwen3.6-flash",
                            "model_name": "Qwen3.6-Flash",
                            "deep_thinking": false,
                            "vision": true,
                            "upstream_api_format": "responses",
                            "enabled_tools": ["function", "web_search"]
                        },
                        {
                            "model_id": "qwen3-coder-plus",
                            "model_name": "Qwen3-Coder-Plus",
                            "deep_thinking": false
                        },
                        {
                            "model_id": "deepseek-v4-pro",
                            "model_name": "DeepSeek-V4-Pro",
                            "deep_thinking": false,
                            "upstream_api_format": "responses",
                            "enabled_tools": ["function", "web_search"]
                        },
                        {
                            "model_id": "deepseek-v4.1-flash-1017",
                            "model_name": "DeepSeek-V4.1-Flash-1017",
                            "deep_thinking": true,
                            "vision": true,
                            "upstream_api_format": "responses",
                            "enabled_tools": ["function", "web_search"]
                        },
                        {
                            "model_id": "deepseek-v4.1-flash-1214",
                            "model_name": "DeepSeek-V4.1-Flash-1214",
                            "deep_thinking": true,
                            "vision": true,
                            "upstream_api_format": "responses",
                            "enabled_tools": ["function", "web_search"]
                        },
                        {
                            "model_id": "qwen4-max",
                            "model_name": "Qwen4 Max",
                            "deep_thinking": true,
                            "vision": true,
                            "enabled_tools": ["function", "web_search"],
                            "upstream_api_format": "responses"
                        },
                        {
                            "model_id": "qwen3.8-flash",
                            "model_name": "Qwen3.8 Flash",
                            "deep_thinking": true,
                            "vision": true,
                            "enabled_tools": ["function", "web_search"],
                            "upstream_api_format": "responses"
                        }
                    ]
                },
                {
                    "model_type": 2,
                    "models": [
                        {
                            "model_id": "qwen3.7-text-embedding",
                            "model_name": "Qwen3.7-text-embedding",
                            "dimensions": 1024,
                            "max_tokens": 131072
                        },
                        {
                            "model_id": "text-embedding-v4",
                            "model_name": "Qwen-text-embedding-v4",
                            "dimensions": 1024,
                            "max_tokens": 2048
                        },
                        {
                            "model_id": "text-embedding-v3",
                            "model_name": "Qwen-text-embedding-v3",
                            "dimensions": 1024,
                            "max_tokens": 2048
                        }
                    ]
                },
                {
                    "model_type": 3,
                    "models": [
                        {
                            "model_id": "qwen3.7-text-rerank",
                            "model_name": "Qwen3.7-Text-Rerank"
                        },
                        {
                            "model_id": "qwen-gte-rerank-v2",
                            "model_name": "Qwen-gte-rerank-v2"
                        }
                    ]
                }
            ]
        },
        {
            "platform_name": "火山方舟",
            "platform_id": "volcengine",
            "channel_type": 900,
            "can_multiple": false,
            "categories": [
                {
                    "model_type": 1,
                    "models": [
                        {
                            "model_id": "doubao-seed-2-0-lite-260428",
                            "model_name": "Doubao-Seed-2.0-Lite",
                            "deep_thinking": true
                        },
                        {
                            "model_id": "doubao-seed-2-0-mini-260428",
                            "model_name": "Doubao-Seed-2.0-Mini",
                            "deep_thinking": true
                        },
                        {
                            "model_id": "doubao-seed-2-0-pro-260215",
                            "model_name": "Doubao-Seed-2.0-Pro",
                            "deep_thinking": true
                        },
                        {
                            "model_id": "doubao-seed-2-0-code-preview-260215",
                            "model_name": "Doubao-Seed-2.0-Code",
                            "deep_thinking": true
                        },
                        {
                            "model_id": "doubao-seed-1-6-251015",
                            "model_name": "Doubao-Seed-1.6",
                            "deep_thinking": true
                        },
                        {
                            "model_id": "doubao-seed-1-6-flash-250828",
                            "model_name": "Doubao-Seed-1.6-flash",
                            "deep_thinking": false
                        },
                        {
                            "model_id": "deepseek-v4-pro-ga-260813",
                            "model_name": "DeepSeek-V4-Pro",
                            "deep_thinking": false
                        },
                        {
                            "model_id": "deepseek-v4-1-flash-261017",
                            "model_name": "DeepSeek-V4.1-Flash",
                            "deep_thinking": true,
                            "vision": true,
                            "upstream_api_format": "responses",
                            "enabled_tools": ["function", "web_search"]
                        },
                        {
                            "model_id": "deepseek-v4-1-flash-261214",
                            "model_name": "DeepSeek-V4.1-Flash-261214",
                            "deep_thinking": true,
                            "vision": true,
                            "enabled_tools": ["function", "web_search"],
                            "upstream_api_format": "responses"
                        },
                        {
                            "model_id": "doubao-seed-2-1-lite-260915",
                            "model_name": "Doubao-Seed-2.1-Lite-260915",
                            "deep_thinking": true,
                            "vision": true,
                            "enabled_tools": ["function", "web_search"],
                            "upstream_api_format": "responses"
                        },
                        {
                            "model_id": "doubao-seed-evolving",
                            "model_name": "Doubao-Seed-Evolving",
                            "deep_thinking": true,
                            "vision": true,
                            "enabled_tools": ["function", "web_search"],
                            "upstream_api_format": "responses"
                        }
                    ]
                },
                {
                    "model_type": 2,
                    "models": [
                        {
                            "model_id": "doubao-embedding-large-text-250515",
                            "model_name": "Doubao-embedding-large",
                            "dimensions": 2048,
                            "max_tokens": 8192
                        },
                        {
                            "model_id": "doubao-embedding-text-240715",
                            "model_name": "Doubao-embedding-text",
                            "dimensions": 2560,
                            "max_tokens": 8192
                        }
                    ]
                }
            ]
        },
        {
            "platform_name": "月之暗面",
            "platform_id": "moonshot",
            "channel_type": 25,
            "can_multiple": false,
            "categories": [
                {
                    "model_type": 1,
                    "models": [
                        {
                            "model_id": "kimi-k2.7-code",
                            "model_name": "Kimi K2.7 Code",
                            "deep_thinking": false
                        },
                        {
                            "model_id": "kimi-k2.6",
                            "model_name": "Kimi K2.6",
                            "deep_thinking": false
                        },
                        {
                            "model_id": "kimi-k2.5",
                            "model_name": "Kimi K2.5",
                            "deep_thinking": false
                        },
                        {
                            "model_id": "moonshot-v1-128k",
                            "model_name": "Moonshot V1 128K",
                            "deep_thinking": false
                        },
                        {
                            "model_id": "moonshot-v1-32k",
                            "model_name": "Moonshot V1 32K",
                            "deep_thinking": false
                        },
                        {
                            "model_id": "moonshot-v1-8k",
                            "model_name": "Moonshot V1 8K",
                            "deep_thinking": false
                        },
                        {
                            "model_id": "moonshot-v1-8k-vision-preview",
                            "model_name": "Moonshot V1 8K Vision Preview",
                            "deep_thinking": false,
                            "vision": true
                        },
                        {
                            "model_id": "moonshot-v1-32k-vision-preview",
                            "model_name": "Moonshot V1 32K Vision Preview",
                            "deep_thinking": false,
                            "vision": true
                        },
                        {
                            "model_id": "moonshot-v1-128k-vision-preview",
                            "model_name": "Moonshot V1 128K Vision Preview",
                            "deep_thinking": false,
                            "vision": true
                        },
                        {
                            "model_id": "kimi-k3.1-pro",
                            "model_name": "Kimi-K3.1-Pro",
                            "deep_thinking": true,
                            "vision": true
                        },
                        {
                            "model_id": "kimi-k3",
                            "model_name": "Kimi-K3",
                            "deep_thinking": true,
                            "vision": true
                        },
                        {
                            "model_id": "kimi-k3.1-pro-highspeed",
                            "model_name": "Kimi-K3.1-Pro-Highspeed",
                            "deep_thinking": true,
                            "vision": true
                        }
                    ]
                }
            ]
        },
        {
            "platform_name": "Gemini",
            "platform_id": "gemini",
            "channel_type": 24,
            "can_multiple": false,
            "categories": [
                {
                    "model_type": 1,
                    "models": [
                        {
                            "model_id": "gemini-3.5-flash",
                            "model_name": "Gemini 3.5 Flash",
                            "deep_thinking": false
                        },
                        {
                            "model_id": "gemini-3.1-flash-lite",
                            "model_name": "Gemini 3.1 Flash Lite",
                            "deep_thinking": false
                        },
                        {
                            "model_id": "gemini-3.1-pro-preview",
                            "model_name": "Gemini 3.1 Pro Preview",
                            "deep_thinking": true
                        },
                        {
                            "model_id": "gemini-2.5-pro",
                            "model_name": "Gemini 2.5 Pro",
                            "deep_thinking": true
                        },
                        {
                            "model_id": "gemini-2.5-flash",
                            "model_name": "Gemini 2.5 Flash",
                            "deep_thinking": false
                        },
                        {
                            "model_id": "gemini-2.5-flash-lite",
                            "model_name": "Gemini 2.5 Flash Lite",
                            "deep_thinking": false
                        },
                        {
                            "model_id": "gemini-3-flash-preview",
                            "model_name": "Gemini 3 Flash Preview",
                            "deep_thinking": false
                        }
                    ]
                }
            ]
        },
        {
            "platform_name": "自定义模型（兼容OpenAI）",
            "platform_id": "custom_openai",
            "channel_type": 1012,
            "can_multiple": true,
            "categories": [
                {
                    "model_type": 1,
                    "models": []
                },
                {
                    "model_type": 2,
                    "models": []
                },
                {
                    "model_type": 3,
                    "models": []
                }
            ]
        },
        {
            "platform_name": "百度千帆ModelBuilder",
            "platform_id": "baidu_qianfan",
            "channel_type": 901,
            "can_multiple": false,
            "categories": [
                {
                    "model_type": 2,
                    "models": [
                        {
                            "model_id": "embedding-v1",
                            "model_name": "Embedding-V1",
                            "dimensions": 384,
                            "max_tokens": 384
                        },
                        {
                            "model_id": "tao-8k",
                            "model_name": "tao-8k",
                            "dimensions": 1024,
                            "max_tokens": 8192
                        },
                        {
                            "model_id": "bge-large-zh",
                            "model_name": "bge-large-zh",
                            "dimensions": 1024,
                            "max_tokens": 512
                        },
                        {
                            "model_id": "bge-large-en",
                            "model_name": "bge-large-en",
                            "dimensions": 1024,
                            "max_tokens": 512
                        },
                        {
                            "model_id": "qwen3-embedding-0.6b",
                            "model_name": "Qwen3-Embedding-0.6B",
                            "dimensions": 1024,
                            "max_tokens": 8192
                        },
                        {
                            "model_id": "qwen3-embedding-4b",
                            "model_name": "Qwen3-Embedding-4B",
                            "dimensions": 2560,
                            "max_tokens": 8192
                        },
                        {
                            "model_id": "qwen3-embedding-8b",
                            "model_name": "Qwen3-Embedding-8B",
                            "dimensions": 4096,
                            "max_tokens": 8192
                        }
                    ]
                },
                {
                    "model_type": 3,
                    "models": [
                        {
                            "model_id": "bce-reranker-base",
                            "model_name": "bce-reranker-base"
                        },
                        {
                            "model_id": "qwen3-reranker-0.6b",
                            "model_name": "Qwen3-Reranker-0.6B"
                        },
                        {
                            "model_id": "qwen3-reranker-8b",
                            "model_name": "Qwen3-Reranker-8B"
                        }
                    ]
                }
            ]
        }
        ,
        {
            "platform_name": "GLM Coding Plan",
            "platform_id": "glm_coding_plan",
            "channel_type": 1018,
            "base_url": "https://open.bigmodel.cn/api/coding/paas/v4",
            "can_multiple": false,
            "categories": [
                {
                    "model_type": 1,
                    "category_id": "chat",
                    "models": [
                        {
                            "model_id": "glm-5.3",
                            "model_name": "GLM-5.3",
                            "deep_thinking": true,
                            "vision": false
                        },
                        {
                            "model_id": "glm-5.3-flash",
                            "model_name": "GLM-5.3-Flash",
                            "deep_thinking": true,
                            "vision": true
                        },
                        {
                            "model_id": "glm-5.2",
                            "model_name": "GLM-5.2",
                            "deep_thinking": true,
                            "vision": false
                        },
                        {
                            "model_id": "glm-4.7",
                            "model_name": "GLM-4.7",
                            "deep_thinking": false,
                            "vision": false
                        },
                        {
                            "model_id": "glm-5.4",
                            "model_name": "GLM-5.4",
                            "deep_thinking": true
                        }
                    ]
                }
            ]
        }
        ,
        {
            "platform_name": "腾讯云 TokenHub",
            "platform_id": "tencent_tokenhub",
            "channel_type": 1019,
            "base_url": "https://tokenhub.tencentmaas.com",
            "can_multiple": true,
            "categories": [
                {
                    "model_type": 1,
                    "models": [
                        {
                            "model_id": "hy4-preview",
                            "model_name": "Hy4-Preview",
                            "deep_thinking": true,
                            "vision": false
                        },
                        {
                            "model_id": "hy3",
                            "model_name": "Hy3",
                            "deep_thinking": true,
                            "vision": false
                        },
                        {
                            "model_id": "deepseek-v4-pro",
                            "model_name": "DeepSeek-V4-Pro",
                            "deep_thinking": true,
                            "vision": false
                        },
                        {
                            "model_id": "deepseek/deepseek-flash",
                            "model_name": "DeepSeek-V4.1-Flash",
                            "deep_thinking": true,
                            "vision": true
                        },
                        {
                            "model_id": "kimi-k3",
                            "model_name": "Kimi-K3",
                            "deep_thinking": true,
                            "vision": true
                        },
                        {
                            "model_id": "hy4-flash",
                            "model_name": "HY4 Flash",
                            "deep_thinking": true,
                            "vision": true
                        },
                        {
                            "model_id": "hy4",
                            "model_name": "HY4",
                            "deep_thinking": true,
                            "vision": true
                        }
                    ]
                },
                {
                    "model_type": 2,
                    "models": [
                        {
                            "model_id": "kinfra-text-embedding-4b",
                            "model_name": "Kinfra-Text-Embedding-4B",
                            "dimensions": 2560,
                            "max_tokens": 32768
                        },
                        {
                            "model_id": "kinfra-text-embedding-0.6b",
                            "model_name": "Kinfra-Text-Embedding-0.6B",
                            "dimensions": 1024,
                            "max_tokens": 32768
                        }
                    ]
                }
            ]
        }
    ]
}`
