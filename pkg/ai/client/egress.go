package client

import (
	"net/url"
	"strconv"

	"tellurion-agent/pkg/ai/tools"
)

// 出网声明来源（ADR-0004）：工具只能声明「我依赖的 client 指向哪里」，
// 而客户端的端点来自装配，不是运行期参数。因此每个面向工具的 client 都
// 把自己的 baseURL 折成 NetworkTarget 暴露出来，工具实现 DeclareNetwork
// 时直接取；运行期闸门（tools.NetworkGuard）再按这份声明判定。

// networkTargetsFromBase 把 baseURL 折成单条出网目标；解析不出主机时
// 返回空（工具因此「什么都没声明」，运行期一律被拒，fail-closed）。
func networkTargetsFromBase(raw string) []tools.NetworkTarget {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return nil
	}
	port := 0
	if p := u.Port(); p != "" {
		if n, convErr := strconv.Atoi(p); convErr == nil {
			port = n
		}
	}
	return []tools.NetworkTarget{{Protocol: u.Scheme, Host: u.Hostname(), Port: port}}
}

// NetworkTargets 返回本客户端的出网声明。
func (c *BacktestClient) NetworkTargets() []tools.NetworkTarget {
	return networkTargetsFromBase(c.baseURL)
}

// NetworkTargets 返回本客户端的出网声明。
func (c *FactorClient) NetworkTargets() []tools.NetworkTarget {
	return networkTargetsFromBase(c.baseURL)
}

// NetworkTargets 返回本客户端的出网声明。
func (c *ExpressionClient) NetworkTargets() []tools.NetworkTarget {
	return networkTargetsFromBase(c.baseURL)
}

// NetworkTargets 返回本客户端的出网声明。
func (c *StrategyClient) NetworkTargets() []tools.NetworkTarget {
	return networkTargetsFromBase(c.baseURL)
}

// NetworkTargets 返回本客户端的出网声明。
func (c *RiskClient) NetworkTargets() []tools.NetworkTarget {
	return networkTargetsFromBase(c.baseURL)
}

// NetworkTargets 返回本客户端的出网声明。
func (c *ReferenceDataClient) NetworkTargets() []tools.NetworkTarget {
	return networkTargetsFromBase(c.baseURL)
}
