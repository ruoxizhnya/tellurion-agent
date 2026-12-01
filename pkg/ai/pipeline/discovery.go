package pipeline

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"tellurion-agent/pkg/ai/agents"
	"tellurion-agent/pkg/ai/gene_pool"
)

// DiscoveryPipeline orchestrates the factor discovery process.
type DiscoveryPipeline struct {
	researchAgent *agents.ResearchAgent
	validateAgent *agents.ValidateAgent
	factorPool    *gene_pool.FactorPool
	mutator       *gene_pool.Mutator
}

// DiscoveryConfig configures the discovery pipeline.
type DiscoveryConfig struct {
	Topics             []string
	MutationsPerFactor int
	ValidationLevel    agents.ValidationLevel
	MinIC              float64
	BatchSize          int
	// LockedParams 是 **run 级显式锁定口径**（V-40.P2 校验腿）：L3/L4 校验回测
	// 要带的 fill_timing / slippage_rate / commission_rate 从这里取。
	// nil = 这次 run 没配口径：校验器不会代填，L3/L4 判「不可校验」且不计通过。
	LockedParams map[string]interface{}
}

// DiscoveryResult holds the results of a discovery run.
type DiscoveryResult struct {
	Generated  int                     `json:"generated"`
	Validated  int                     `json:"validated"`
	Rejected   int                     `json:"rejected"`
	TopFactors []*gene_pool.FactorGene `json:"top_factors"`
	Errors     []string                `json:"errors,omitempty"`
	Duration   time.Duration           `json:"duration"`
	// LockedParams 是本次 run 校验回测实际使用的锁定口径（原样记录
	// DiscoveryConfig.LockedParams），让「这次校验用的什么口径」可追。
	// nil 表示这次 run 没有声明口径。
	LockedParams map[string]interface{} `json:"locked_params,omitempty"`
	// Unverifiable 是因「锁定口径不可校验」而没通过的策略条数。
	Unverifiable int `json:"unverifiable,omitempty"`
}

// NewDiscoveryPipeline creates a new discovery pipeline.
//
// QT-17 S3-c-4：不再接收 expression.DataProvider —— 因子求值走
// `*agents.ValidateAgent` 注入的 HTTP 面，pipeline 本地不持有求值器。
func NewDiscoveryPipeline(
	researchAgent *agents.ResearchAgent,
	validateAgent *agents.ValidateAgent,
	factorPool *gene_pool.FactorPool,
) *DiscoveryPipeline {
	return &DiscoveryPipeline{
		researchAgent: researchAgent,
		validateAgent: validateAgent,
		factorPool:    factorPool,
		mutator:       gene_pool.NewMutator(time.Now().UnixNano()),
	}
}

// Run executes the full discovery pipeline.
func (p *DiscoveryPipeline) Run(ctx context.Context, config DiscoveryConfig) (*DiscoveryResult, error) {
	start := time.Now()
	result := &DiscoveryResult{
		TopFactors: []*gene_pool.FactorGene{},
		Errors:     []string{},
	}

	// Phase 1: Generate hypotheses from topics
	hypotheses := p.generateHypotheses(ctx, config.Topics)
	result.Generated = len(hypotheses)

	// Phase 2: Mutate factors
	mutated := p.mutateFactors(hypotheses, config.MutationsPerFactor)

	// Phase 3: Validate all factors
	// 口径随产物落账：本次 run 用的是哪份锁定声明，报告里可追。
	result.LockedParams = cloneDeclaration(config.LockedParams)
	validated, rejected, unverifiable, issues := p.validateFactors(
		ctx, mutated, config.ValidationLevel, config.MinIC, config.LockedParams)
	result.Validated = validated
	result.Rejected = rejected
	result.Unverifiable = unverifiable
	result.Errors = append(result.Errors, issues...)

	// Phase 4: Save to gene pool
	if p.factorPool != nil {
		if err := p.saveToPool(ctx, mutated); err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("save to pool failed: %v", err))
		}
	}

	// Collect top factors
	for _, gene := range mutated {
		if gene.Status == "validated" {
			result.TopFactors = append(result.TopFactors, gene)
		}
	}

	result.Duration = time.Since(start)
	return result, nil
}

// RunBatch runs discovery on a batch of topics concurrently.
func (p *DiscoveryPipeline) RunBatch(ctx context.Context, configs []DiscoveryConfig) ([]*DiscoveryResult, error) {
	var wg sync.WaitGroup
	results := make([]*DiscoveryResult, len(configs))
	var mu sync.Mutex
	var errs []string

	for i, config := range configs {
		wg.Add(1)
		go func(idx int, cfg DiscoveryConfig) {
			defer wg.Done()

			result, err := p.Run(ctx, cfg)
			if err != nil {
				mu.Lock()
				errs = append(errs, fmt.Sprintf("batch %d: %v", idx, err))
				mu.Unlock()
			}
			results[idx] = result
		}(i, config)
	}

	wg.Wait()

	if len(errs) > 0 {
		return results, fmt.Errorf("batch errors: %v", errs)
	}
	return results, nil
}

// generateHypotheses generates factor hypotheses from topics.
func (p *DiscoveryPipeline) generateHypotheses(ctx context.Context, topics []string) []*gene_pool.FactorGene {
	var genes []*gene_pool.FactorGene

	for _, topic := range topics {
		hypothesis, err := p.researchAgent.GenerateHypothesis(ctx, topic)
		if err != nil {
			continue // Skip failed hypotheses
		}

		gene := &gene_pool.FactorGene{
			ID:          hypothesis.ID,
			Name:        hypothesis.Name,
			Category:    hypothesis.Category,
			Formula:     hypothesis.Formula,
			Description: hypothesis.Description,
			Rationale:   hypothesis.Rationale,
			Status:      "pending",
			CreatedAt:   time.Now(),
			UpdatedAt:   time.Now(),
		}
		genes = append(genes, gene)
	}

	return genes
}

// mutateFactors applies mutations to generate variants.
func (p *DiscoveryPipeline) mutateFactors(genes []*gene_pool.FactorGene, mutationsPerFactor int) []*gene_pool.FactorGene {
	var allGenes []*gene_pool.FactorGene

	// Include originals
	allGenes = append(allGenes, genes...)

	// Generate mutations
	for _, gene := range genes {
		for i := 0; i < mutationsPerFactor; i++ {
			mutatedFormula, mutType, err := p.mutator.Mutate(gene.Formula)
			if err != nil {
				continue
			}

			mutatedGene := &gene_pool.FactorGene{
				ID:          fmt.Sprintf("%s_mut%d_%s", gene.ID, i+1, mutType),
				Name:        fmt.Sprintf("%s (%s)", gene.Name, mutType),
				Category:    gene.Category,
				Formula:     mutatedFormula,
				Description: fmt.Sprintf("Mutation of %s: %s", gene.Name, mutType),
				ParentIDs:   []string{gene.ID},
				Generation:  gene.Generation + 1,
				Status:      "pending",
				CreatedAt:   time.Now(),
				UpdatedAt:   time.Now(),
			}
			allGenes = append(allGenes, mutatedGene)
		}
	}

	return allGenes
}

// validateFactors validates all factors and returns counts.
//
// 闸门语义（V-40.P2 校验腿）：level ≥ L3 的校验必须真的在**带锁口径**下跑完
// 回测才算通过。LockStatus 不是 locked（没声明口径、声明不全、core 判 drift、
// 或压根没执行回测）一律 rejected，并把原因写进 issues —— 不许把「不可校验」
// 当成通过：那等于以「符合口径」的名义把验证阶段关掉。
func (p *DiscoveryPipeline) validateFactors(ctx context.Context, genes []*gene_pool.FactorGene, level agents.ValidationLevel, minIC float64, declaration map[string]interface{}) (validated, rejected, unverifiable int, issues []string) {
	requiresBacktest := level >= agents.L3StandardBacktest

	for _, gene := range genes {
		result, err := p.validateAgent.ValidateGeneWithDeclaration(ctx, gene, level, declaration)
		if err != nil {
			gene.Status = "rejected"
			rejected++
			continue
		}

		if requiresBacktest && result.LockStatus != agents.LockStatusLocked {
			gene.Status = "rejected"
			rejected++
			if result.LockStatus != agents.LockStatusDrift {
				unverifiable++
			}
			issues = append(issues, lockGateMessage(gene.ID, result))
			continue
		}

		if result.Passed && gene.IC >= minIC {
			gene.Status = "validated"
			validated++
		} else {
			gene.Status = "rejected"
			rejected++
		}
	}

	return validated, rejected, unverifiable, issues
}

// lockGateMessage 把「不可校验 / 漂移」转成报告里可追的一句话：点名缺哪些键，
// 以及去哪儿配。
func lockGateMessage(geneID string, result *agents.ValidationResult) string {
	switch result.LockStatus {
	case agents.LockStatusDrift:
		return fmt.Sprintf("策略 %s 校验失败：锁定口径漂移（不可重试）：%s",
			geneID, strings.Join(result.LockIssues, "；"))
	case agents.LockStatusUnverifiable:
		return fmt.Sprintf(
			"策略 %s 不可校验：锁定口径不完整（%s）—— 在 run 级配置 DiscoveryConfig.LockedParams 里显式声明 fill_timing / slippage_rate / commission_rate",
			geneID, strings.Join(result.LockIssues, "；"))
	default:
		return fmt.Sprintf(
			"策略 %s 不可校验：level=%d 的校验没有真实执行带锁回测（缺少回测客户端或执行体）—— 装上回测客户端并在 run 级配置 DiscoveryConfig.LockedParams 后才能算通过",
			geneID, result.Level)
	}
}

// cloneDeclaration 复制 run 级声明：产物里的口径不能与调用方共享底层 map
// （调用方后续改配置不该改写已交付的报告）。
func cloneDeclaration(declaration map[string]interface{}) map[string]interface{} {
	if declaration == nil {
		return nil
	}
	out := make(map[string]interface{}, len(declaration))
	for key, value := range declaration {
		out[key] = value
	}
	return out
}

// saveToPool saves validated factors to the gene pool.
func (p *DiscoveryPipeline) saveToPool(ctx context.Context, genes []*gene_pool.FactorGene) error {
	for _, gene := range genes {
		if err := p.factorPool.Save(ctx, gene); err != nil {
			return fmt.Errorf("save gene %s: %w", gene.ID, err)
		}
	}
	return nil
}

// GetTopFactors retrieves the top N factors from the gene pool.
func (p *DiscoveryPipeline) GetTopFactors(ctx context.Context, n int) ([]*gene_pool.FactorGene, error) {
	if p.factorPool == nil {
		return nil, fmt.Errorf("factor pool not configured")
	}
	return p.factorPool.GetTopFactors(ctx, n)
}
