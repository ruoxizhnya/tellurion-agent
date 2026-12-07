// Package loop 提供 P1-2 的循环控制器：让搜索算法（或 LLM）能连续调用
// 底座，并随时响应中断。
//
// 职责边界很清楚：**控制器不搜索参数，也不评价结果**。参数由 Proposer 想，
// 好坏由验证器（P2-9）判。控制器只管节奏 —— 分配 seq、把每一步接到链路上、
// 该停就停。把这三者混在一起，就会得到那种既不能换算法、又讲不清为什么停
// 的东西。
package loop

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/ruoxizhnya/tellurion-contracts/domain"
	studied "github.com/ruoxizhnya/tellurion-contracts/research"
	"tellurion-agent/pkg/ai/debate"
	"tellurion-agent/pkg/ai/memory"
	"tellurion-agent/pkg/ai/pipeline"
	"tellurion-agent/pkg/ai/validation"
	"tellurion-agent/pkg/aistore"
)

// TryRunner 跑一次尝试。*pipeline.Pipeline 天然满足它。
//
// 用接口而不是具体类型，是为了让控制器能被独立测试：真 pipeline 要解析意图、
// 生成 YAML、编译校验，慢且与本层职责无关。
type TryRunner interface {
	Execute(ctx context.Context, description string, runner pipeline.BacktestRunner) (*pipeline.Result, error)
}

// Proposer 提议下一组参数。它看得到已经试过什么（**含失败**），据此决定
// 下一步往哪走。
//
// 随机搜索、TPE、遗传、乃至 LLM 都可以是 Proposer —— 控制器不关心参数是怎么
// 想出来的。
type Proposer interface {
	Suggest(observed []Observation) Suggestion
}

// Observation 是一次已完成的尝试，供 Proposer 学习。
type Observation struct {
	Seq    int
	Params map[string]any
	Value  float64 // 目标值，越小越好
	OK     bool    // false = 这次尝试失败了，Value 无意义
}

// Suggestion 是 Proposer 给出的下一步。
type Suggestion struct {
	Params map[string]any
	// ParentSeq 指这次尝试由哪一次衍生而来（nil = 无父代，例如首轮随机探索）。
	//
	// 之所以用 seq 而不是库里的 experiment ID：Proposer 只看得见 seq，
	// 翻译成 ID 是控制器的活（它才知道哪一行落在哪个 ID 上）。
	ParentSeq *int
	// Hypothesis 说清「为什么试这个」。只有参数没有理由，回放时就讲不成
	// 故事 —— 而「为什么转到下一步」正是 P1-1c 要的东西。
	Hypothesis string
	// MemoryRefs 是这次提议引用的经验条目（V-41 P5）。空 = 没用到记忆。
	// 控制器按它落「哪条记忆影响了哪个决策」的归属。
	MemoryRefs []string
	// MemoryNote 说明记忆这次怎么用的：召回了什么、过期/矛盾有没有、
	// 读不到时为什么降级。它进 Hypothesis 也进决策记录。
	MemoryNote string
}

// StopReason 说明一轮探索为什么停下。
type StopReason string

const (
	// StopExhausted 试满了配置次数。
	StopExhausted StopReason = "exhausted"
	// StopCancelled 被叫停（ctx 取消或主动 Stop）。
	StopCancelled StopReason = "cancelled"
)

// Attempt 是一次尝试的结果。
type Attempt struct {
	Seq          int
	Params       map[string]any
	Hypothesis   string
	ExperimentID int64            // 实验日志的行 ID；0 = 这一路没记日志
	Result       *pipeline.Result // 即使失败也非 nil（pipeline 会带上失败信息）
	Err          error
	Value        float64
	OK           bool
	// NumTrials 是喂给统计维的累计尝试数（含本轮之前的持久化计数）。它与
	// Seq 不同：重启后 Seq 从 0 重来，NumTrials 不会。
	NumTrials int `json:"num_trials"`

	// Verdict 是验证器链对这次尝试的裁决（P2-9）。
	//
	// 只有跑出回测结果的尝试才有 —— 失败的尝试没有可被证伪的东西。
	// 质疑清单和概率都在这里，观察页直接拿去展示，不必再算一遍。
	Verdict *validation.Verdict `json:"verdict,omitempty"`

	// MemoryRefs 是这次尝试的提议所引用的经验（V-41 P5）。
	// 它与 Verdict 一样是「可解释性证据」：回看一行实验就知道当时记住了什么。
	MemoryRefs []string `json:"memory_refs,omitempty"`

	// ResearchContext 是这次尝试的协议化研究坐标（V3.0 M0-01，契约类型）。
	// nil = 没有研究坐标（旧请求 / 非协议轮次）；非 nil 时 pipeline 会把它写进
	// params.research_context，且写不进去就判这次尝试失败。
	ResearchContext *studied.ResearchContext `json:"research_context,omitempty"`
}

// RunResult 是一轮探索的结果。
type RunResult struct {
	RunID string
	Tries []Attempt
	// Stopped 说明怎么停的。叫停和跑满是两回事 —— 一轮被叫停的探索，
	// 其「最优」的可信度完全不同。
	Stopped StopReason
	Best    *Attempt // 没有一次成功时为 nil
	// Admission 是本轮交易委员会的准入结果（V-41 P3）。
	//
	// 它在**跑完之后**由委员会依据本轮产物给出：三态之一（通过 / 拒绝 / 未开会），
	// 必填。没有它、或它不是 AdmissionPassed，这一轮的结果都不算交付 ——
	// 「没开会」永远不等于「通过」。
	Admission *Admission `json:"admission,omitempty"`
}

// Config 是一轮探索的配置。
type Config struct {
	RunID string // 空则自动生成
	// Description 交给 pipeline 的意图描述（本轮探索要试的那个方向）。
	Description string
	// MaxTries 最多试多少次。必须为正 —— 0 会被默默读成「跑完了一轮 0 次」，
	// 那比报错更糟。
	MaxTries int
	// DatasetSplit 这批尝试用的数据划分。空则按 train 记 —— 默认必须显式
	// 偏向训练期，而不是留空让人分不清这行用的哪份数据。
	DatasetSplit string
	// StartDate / EndDate 覆盖本轮的回测区间（空 = 用 YAML 的默认区间）。
	// 时点成分按区间筛，区间直接决定票池取哪一段 —— 必须能传下去，不能只留
	// 一个「展示用」的字段。两者必须同时给或同时留空。
	StartDate, EndDate string
	// StockPool 是调用方显式给的票池（空 = 由 pipeline 按 universe 解析）。
	// 给了它就不再有别名解析：这是「配置直给票池」的通道。
	StockPool []string
	// Bias 是偏差维的输入（前视 / 幸存者 / 复权口径）。
	//
	// 它是**全局口径**而不是每次尝试的属性：行情是不是前复权、股票池按哪个
	// 名单取的，这些对整轮探索都一样。所以由调用方（handler）给一次，
	// 而不是控制器自己猜。留空 = 偏差维未评估（会在质疑清单里明说）。
	Bias validation.BiasInput

	// OnAttempt 在每次尝试结束后调用（P1-3）。成功失败都会调。
	//
	// 没有它，一轮几十上百次尝试在跑完之前完全是黑盒 —— 观察者既不知道
	// 正在试什么，也没法中途判断该不该叫停。回调是同步的，别在里面做慢事。
	OnAttempt func(Attempt)

	// ResearchTrial 为每次尝试登记研究坐标（V3.0 M0-01）。
	//
	// nil = 不启用研究坐标（既有行为，pipeline 不写 params.research_context）。
	// 非 nil 时返回的坐标（契约类型）会写进该次 experiment；返回 error 则该次
	// 尝试直接判失败并把原因放进 Attempt.Err —— 登记失败不得被静默忽略。
	ResearchTrial func(ctx context.Context, seq int) (*studied.ResearchContext, error)
}

// TrialCounter 提供某一轮已落库的尝试计数。
//
// 控制器自己只有内存 seq，进程一重启就归零；这个端口把「试了多少次」重新
// 接回 ai.experiments 的行。*aistore.Store 满足它。
type TrialCounter interface {
	ExperimentTrialStats(ctx context.Context, runID string) (aistore.TrialStats, error)
}

// Direction 是一条人类指方向（G2），只作用于本轮**后续**尝试。
//
// 它不是配置：已经跑完的尝试不会因为后来指了方向而重算。把它记在 Attempt 的
// Hypothesis 里，是为了让「这一轮后来被带去哪」在 ai.experiments 里有行可查。
type Direction struct {
	Text string `json:"text"`
	// AttemptSeq 记录用户是从哪张候选卡指的方向；nil = 卡外指方向。
	AttemptSeq *int      `json:"attempt_seq,omitempty"`
	At         time.Time `json:"at"`
}

// Controller 驱动一轮探索。
type Controller struct {
	runner   TryRunner
	backtest pipeline.BacktestRunner
	proposer Proposer
	// committee 是本轮跑完后开会的交易委员会（V-41 P3）。
	//
	// 默认装配 `debate.Committee`（按真实产物投票的规则委员会）。nil = 未装配：
	// Run 直接报「未装配」，一次都不跑 —— 没有委员会就没有「通过」可言。
	committee Committee
	// counter 是本轮已落库计数的来源。nil = 只用内存 seq（未连库的测试形态）。
	// 生产装配必须接上，否则重启后的多重检验校正会把分母算小。
	counter TrialCounter
	// memory 是记忆归因账本（V-41 P5）。nil = 不做归因。
	//
	// 接上后，每次提议用到经验就必须留下「哪条记忆影响了哪个决策」——
	// 记不进去就拒绝继续：用了记忆却不留归属，等于事后讲不清为什么这么试。
	memory MemoryAttribution

	mu      sync.Mutex
	stopped bool
	// directions 是人类在运行期追加的指方向（G2）。与 stopped 同一把锁 ——
	// 它们都是「跑的过程中被外面的手改过的状态」。
	directions []Direction
}

// NewController 构造控制器。backtest 可以为 nil，此时 pipeline 会跳过回测
// 阶段（用于只想看配置生成、不想真跑的场景）。
//
// 委员会默认装配 `debate.Committee`：它是按本轮真实产物投票的规则委员会，
// 不是橡皮图章。要换实现（含测试替身）用 WithCommittee；置 nil 会让 Run
// 以「未装配」失败 —— 那是刻意的，别为了让调用方少写一行就放行。
func NewController(runner TryRunner, proposer Proposer, backtest pipeline.BacktestRunner) *Controller {
	return &Controller{
		runner:    runner,
		proposer:  proposer,
		backtest:  backtest,
		committee: debate.Committee{},
	}
}

// WithCommittee 换掉本轮的交易委员会。nil 合法 = 显式声明未装配，
// Run 会报 ErrCommitteeNotWired 而不是静默放行。
func (c *Controller) WithCommittee(committee Committee) *Controller {
	c.committee = committee
	return c
}

// WithTrialCounter 接上持久化计数来源（nil 合法，回退到内存 seq）。
func (c *Controller) WithTrialCounter(counter TrialCounter) *Controller {
	c.counter = counter
	return c
}

// WithMemory 接上记忆归因账本（V-41 P5）。nil 合法 = 不记归因。
func (c *Controller) WithMemory(m MemoryAttribution) *Controller {
	c.memory = m
	return c
}

// Stop 请求停止。不等待正在跑的那次尝试结束 —— 它会在下一次尝试开始前生效。
//
// 之所以不是「立刻杀掉当前尝试」：跑到一半被掐断的实验，其状态既不是成功
// 也不是失败，回放时最难解释。让它跑完、把结果老老实实记下来，反而更干净。
func (c *Controller) Stop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stopped = true
}

func (c *Controller) isStopped() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stopped
}

// Steer 追加一条人类指方向（G2）。空文本被忽略。返回当前累计条数。
//
// 只影响后续尝试：注入方式是把方向文本并进后续每次 Execute 的描述与假设。
// 正在跑的那次不动 —— 与 Stop 同一语义，避免把一次尝试改成半人半机。
func (c *Controller) Steer(text string, attemptSeq *int) int {
	text = strings.TrimSpace(text)
	if text == "" {
		return len(c.Directions())
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.directions = append(c.directions, Direction{Text: text, AttemptSeq: attemptSeq, At: time.Now()})
	return len(c.directions)
}

// Directions 返回当前已追加的指方向快照。
func (c *Controller) Directions() []Direction {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]Direction, len(c.directions))
	copy(out, c.directions)
	return out
}

// applyDirections 把当前方向并进描述与假设。没有方向时原样返回。
func (c *Controller) applyDirections(description, hypothesis string) (string, string) {
	dirs := c.Directions()
	if len(dirs) == 0 {
		return description, hypothesis
	}
	texts := make([]string, 0, len(dirs))
	for _, d := range dirs {
		texts = append(texts, d.Text)
	}
	joined := strings.Join(texts, "；")
	if description != "" {
		description += "\n\n【人类指方向】" + joined
	} else {
		description = "【人类指方向】" + joined
	}
	if hypothesis != "" {
		hypothesis += " | 人指方向: " + joined
	} else {
		hypothesis = "人指方向: " + joined
	}
	return description, hypothesis
}

// Run 连续跑最多 MaxTries 次尝试，直到跑满或被叫停。
//
// 返回 error 只在**配置错误**时（例如 MaxTries 非正）。单次尝试失败不返回
// 错误 —— 它记在对应 Attempt 的 Err 里，并继续往下试。把「某次失败了」和
// 「这一轮失败了」混为一谈，就会因为一次翻车丢掉整轮探索的证据。
func (c *Controller) Run(ctx context.Context, cfg Config) (*RunResult, error) {
	if cfg.MaxTries <= 0 {
		return nil, fmt.Errorf("MaxTries 必须为正，实际 %d", cfg.MaxTries)
	}
	if cfg.RunID == "" {
		cfg.RunID = uuid.New().String()
	}
	if cfg.DatasetSplit == "" {
		cfg.DatasetSplit = aistore.DatasetSplitTrain
	}
	if (cfg.StartDate == "") != (cfg.EndDate == "") {
		return nil, fmt.Errorf("回测区间必须同时给 start/end，实际 start=%q end=%q", cfg.StartDate, cfg.EndDate)
	}

	out := &RunResult{RunID: cfg.RunID, Stopped: StopExhausted}
	// V-41 P3：先确认委员会装配了。
	//
	// 这一条与「证据不足」分开：未装配是装配缺陷，必须报出来而不是落成一次
	// 正常评审 —— 没有委员会，「通过」这个词就没有主语。
	if c.committee == nil {
		return nil, &CommitteeNotWiredError{Topic: cfg.Description}
	}
	// 「试了多少次」从库里重新读一遍，而不是从 0 开始数。进程重启后 seq 会
	// 归零，但实验行还在 —— 拿内存 seq 当分母会把多重检验校正算得过于乐观。
	// 读失败就拒绝开跑：宁可这一轮不跑，也不拿一个偏小的分母去评显著性。
	base := aistore.TrialStats{}
	if c.counter != nil {
		var err error
		base, err = c.counter.ExperimentTrialStats(ctx, cfg.RunID)
		if err != nil {
			return nil, fmt.Errorf("读取 run %q 的已落库尝试计数失败: %w", cfg.RunID, err)
		}
	}
	observed := make([]Observation, 0, cfg.MaxTries)
	// 本轮已完成的成功尝试 —— 它天然就是稳健维要的「参数邻域」：
	// 一轮探索里试过的那些相近参数，正是判断中心点是高原还是尖峰的素材。
	history := make([]validation.NeighborPoint, 0, cfg.MaxTries)
	// existing 是同一批东西的另一面：冗余维要的「组合里已有的策略」。
	// 真实探索轮次里「已有」的最直接来源就是本轮已经跑成功的尝试 ——
	// 不把这里接上，聚合器那套 Existing 逻辑在生产路径上永远收不到输入，
	// 整维恒为未评估（V2 P1b）。
	existing := make(map[string]*domain.BacktestResult, cfg.MaxTries)
	failed := 0
	// seq → 实验日志行 ID。Proposer 只给 seq，翻译成 ID 要靠这张表。
	idBySeq := make(map[int]int64, cfg.MaxTries)

	for seq := 0; seq < cfg.MaxTries; seq++ {
		// 中断检查放在开头而不是结尾：放结尾会多跑一次，而那一次正是用户
		// 明确叫停之后才启动的。
		if ctx.Err() != nil || c.isStopped() {
			out.Stopped = StopCancelled
			break
		}

		sug := c.proposer.Suggest(observed)
		// V-41 P5：把这次提议用到的经验记成一条「决策」，让「哪条记忆影响了
		// 哪个决策」可反查。记不进去就停 —— 用了记忆却不留归属，事后无法解释。
		decisionID := fmt.Sprintf("%s#%d", cfg.RunID, seq)
		if c.memory != nil && len(sug.MemoryRefs) > 0 {
			if err := c.memory.RecordDecision(ctx, memory.Decision{
				ID:       decisionID,
				RunID:    cfg.RunID,
				Seq:      seq,
				EntryIDs: sug.MemoryRefs,
				Summary:  sug.MemoryNote,
			}); err != nil {
				return nil, fmt.Errorf("记录记忆归因失败（决策 %s）：%w", decisionID, err)
			}
		}
		// G2：人类指方向只影响「从下一条开始」的尝试。并进描述（告诉底座）
		// 与假设（落到 ai.experiments 行），已经跑完的尝试不重算。
		description, hypothesis := c.applyDirections(cfg.Description, sug.Hypothesis)

		// M0-01：先登记这次尝试的研究坐标（协议 ref + trial）。登记失败
		// 不吞：该次尝试直接判失败，原因进 Attempt.Err，循环继续跑下一次。
		// 坐标拿不到就照常跑并写日志，等于事后查不到这行属于哪份协议。
		var rc *studied.ResearchContext
		if cfg.ResearchTrial != nil {
			got, err := cfg.ResearchTrial(ctx, seq)
			if err != nil {
				failed++
				ra := Attempt{
					Seq:        seq,
					Params:     sug.Params,
					Hypothesis: hypothesis,
					Err:        fmt.Errorf("研究 trial 登记失败（第 %d 次尝试）: %w", seq, err),
				}
				out.Tries = append(out.Tries, ra)
				observed = append(observed, Observation{Seq: seq, OK: false})
				if cfg.OnAttempt != nil {
					cfg.OnAttempt(ra)
				}
				continue
			}
			rc = got
		}

		execCtx := pipeline.WithExperimentContext(ctx, pipeline.ExperimentContext{
			RunID:           cfg.RunID,
			Seq:             seq,
			ParentID:        resolveParent(idBySeq, sug.ParentSeq),
			Hypothesis:      hypothesis,
			DatasetSplit:    cfg.DatasetSplit,
			ResearchContext: rc,
		})
		// P1-2b：把这次的参数真的交给底座。少了这一步，控制器搜它的、
		// 底座跑自己的 —— 一轮下来是同一个策略重复 N 遍，搜索等于没搜。
		if len(sug.Params) > 0 {
			execCtx = pipeline.WithParameterOverrides(execCtx, sug.Params)
		}
		// 区间与票池是本轮全局口径（不是每次尝试的属性）：在循环里注入一次
		// per-attempt 的 ctx，pipeline 据此覆盖 YAML 默认值。
		if cfg.StartDate != "" {
			execCtx = pipeline.WithDateRange(execCtx, cfg.StartDate, cfg.EndDate)
		}
		if len(cfg.StockPool) > 0 {
			execCtx = pipeline.WithStockPool(execCtx, cfg.StockPool)
		}

		res, err := c.runner.Execute(execCtx, description, c.backtest)

		a := Attempt{
			Seq:             seq,
			Params:          sug.Params,
			Hypothesis:      hypothesis,
			Result:          res,
			Err:             err,
			MemoryRefs:      sug.MemoryRefs,
			ResearchContext: rc,
		}
		if res != nil {
			a.ExperimentID = res.ExperimentID
			idBySeq[seq] = res.ExperimentID
		}
		// 只有「跑完了、有回测结果、且不是无效运行」才算成功。失败时 Value
		// 保持 0，但不能让它混进最优评选 —— 一个没跑出来的 0 会被误读成好结果。
		//
		// OBS-01：无效运行（空票池 / 0 成交 / 零值日期 / 垃圾指标）按失败处理。
		// 引擎已把裁定挂在 result.InvalidReasons 上，这里只消费、不重算 ——
		// 伪造的观测绝不能计入 NumTrials，否则多重检验校正（statistical.go
		// 的 adjP=1-(1-rawP)^N）算出来的 p 值是假的。
		if err == nil && res != nil && res.BacktestResult != nil && len(res.BacktestResult.InvalidReasons) == 0 {
			a.OK = true
			a.Value = objective(res.BacktestResult)
		}

		if a.OK {
			// 验证器在**每次尝试后**跑，不是跑完整轮才跑 ——
			// 观察者要能在中途就看见「这个方向被质疑了」，
			// 而不是等几十次尝试跑完才知道该不该叫停。
			a.NumTrials = base.Total + seq + 1 // 含当前这次，也含失败与重启前的行
			v := validation.ValidateProposal(validation.Proposal{
				Name:         cfg.Description,
				Result:       res.BacktestResult,
				NumTrials:    a.NumTrials,
				FailedTrials: base.Failed + failed,
				Neighbors:    history,
				Bias:         cfg.Bias,
				Existing:     existing,
			})
			a.Verdict = &v

			// 先裁决、后入册：这次尝试不该拿自己当对照物。第 1 次到这里
			// existing 还是空的，冗余维会如实记未评估 —— 缺输入不是通过。
			existing[fmt.Sprintf("本轮第%d次尝试", a.Seq+1)] = res.BacktestResult

			history = append(history, validation.NeighborPoint{
				Params: a.Params,
				Sharpe: res.BacktestResult.SharpeRatio,
				Return: res.BacktestResult.TotalReturn,
			})
		} else {
			failed++
		}

		// 追加放在裁决算完之后 —— Attempt 是值类型，append 拷的是副本。
		// 先 append 再填 Verdict，库里那一版永远是空的（踩过一次）。
		out.Tries = append(out.Tries, a)

		observed = append(observed, Observation{
			Seq: seq, Params: sug.Params, Value: a.Value, OK: a.OK,
		})

		if a.OK && (out.Best == nil || a.Value < out.Best.Value) {
			best := a
			out.Best = &best
		}

		if cfg.OnAttempt != nil {
			cfg.OnAttempt(a)
		}
	}

	// 一次尝试都没跑（例如开跑前就被叫停）：没有可评审的产物，不开会。
	//
	// 这里记「未开会」而不是「通过」：没有结果可交付，也没有结论可下。它与
	// 「证据不足被拒」不同 —— 后者跑了但产物回查不到。
	if len(out.Tries) == 0 {
		adm := DebateGate{}.Admit(nil)
		adm.Reasons = []string{"本轮没有产生任何尝试（开跑前被叫停），没有可评审的产物"}
		out.Admission = &adm
		return out, nil
	}

	// V-41 P3：跑完之后再开会 —— 委员会读的是本轮**已产出**的产物。
	//
	// 为什么不在开跑前判：开跑时还没有回测、没有裁决、没有因子证据，那时要求的
	// 「证据齐全」只能靠开跑前的参数估计冒充，或者把每一条新方向都拒掉。委员会
	// 审的是这一轮的交付物，所以它在交付前开会；拒绝的是结果，不是事实（Tries
	// 照旧留在 out 里，可回查）。
	conclusion := c.committee.Convene(buildDocket(cfg, out))
	adm := DebateGate{}.Admit(conclusion)
	out.Admission = &adm
	if !adm.Passed() {
		return out, &GateRejection{Topic: cfg.Description, Reasons: adm.Reasons}
	}

	return out, nil
}

// resolveParent 把 Proposer 给的 seq 翻译成库里的行 ID。
// 查不到就当没有父代 —— 父子关系是元数据，不是关键路径，不该拖垮整轮。
func resolveParent(idBySeq map[int]int64, seq *int) *int64 {
	if seq == nil {
		return nil
	}
	id, ok := idBySeq[*seq]
	if !ok || id == 0 {
		return nil
	}
	return &id
}

// objective 把回测结果折成一个「越小越好」的标量，给搜索算法当梯度用。
//
// 用负 Sharpe 是因为搜索算法统一做最小化，而我们想要 Sharpe 最大。
//
// 注意这是**搜索时的局部目标**，不是最终评价标准。真正的排序按
// 「高原面积 × 因果强度」（PRODUCT §决策摘要），那是验证器的活，
// 控制器不该越权替它决定什么叫好。
func objective(r *domain.BacktestResult) float64 {
	return -r.SharpeRatio
}
