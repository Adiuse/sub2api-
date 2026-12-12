package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/chatgptweb"
	"github.com/gin-gonic/gin"
)

type chatGPTWebTransportContextKey struct{}

func WithChatGPTWebTransport(ctx context.Context) context.Context {
	return context.WithValue(ctx, chatGPTWebTransportContextKey{}, true)
}

func IsChatGPTWebTransport(ctx context.Context) bool {
	enabled, _ := ctx.Value(chatGPTWebTransportContextKey{}).(bool)
	return enabled
}

func (s *OpenAIGatewayService) newChatGPTWebClient(ctx context.Context, account *Account) (*chatgptweb.Client, error) {
	if account == nil { return nil, errors.New("ChatGPT Web account is nil") }
	credentialAccount := account
	if account.IsShadow() {
		resolved, err := resolveCredentialAccount(ctx, s.accountRepo, account)
		if err != nil { return nil, fmt.Errorf("resolve ChatGPT Web credential account: %w", err) }
		credentialAccount = resolved
	}
	if credentialAccount == nil || !credentialAccount.IsOpenAIOAuth() || credentialAccount.IsOpenAIPersonalAccessToken() || credentialAccount.IsOpenAIAgentIdentity() {
		return nil, errors.New("ChatGPT Web transport requires a regular OpenAI OAuth account")
	}
	token, authMode, err := s.GetAccessToken(ctx, credentialAccount)
	if err != nil { return nil, fmt.Errorf("get ChatGPT Web access token: %w", err) }
	if authMode != "oauth" { return nil, errors.New("ChatGPT Web transport requires OAuth authentication") }
	proxyURL := ""
	if credentialAccount.Proxy != nil && credentialAccount.Proxy.IsActive() && !credentialAccount.Proxy.IsExpired(time.Now()) {
		proxyURL = credentialAccount.Proxy.URL()
	}
	return chatgptweb.New(chatgptweb.Config{
		Upstream:s.httpUpstream, AccessToken:token, ChatGPTAccountID:credentialAccount.GetChatGPTAccountID(),
		DeviceID:credentialAccount.GetOpenAIDeviceID(), UserAgent:credentialAccount.GetOpenAIUserAgent(),
		ProxyURL:proxyURL, AccountID:credentialAccount.ID, AccountConcurrency:credentialAccount.Concurrency,
	})
}

func (s *OpenAIGatewayService) FetchChatGPTWebModels(ctx context.Context, account *Account) ([]chatgptweb.Model, error) {
	client, err := s.newChatGPTWebClient(ctx, account)
	if err != nil { return nil, err }
	return client.Models(WithHTTPUpstreamProfile(ctx, HTTPUpstreamProfileOpenAI))
}

type chatGPTWebChatRequest struct {
	Model string `json:"model"`
	Messages []struct { Role string `json:"role"`; Content json.RawMessage `json:"content"` } `json:"messages"`
	Stream bool `json:"stream"`
	StreamOptions struct { IncludeUsage bool `json:"include_usage"` } `json:"stream_options"`
	Tools []json.RawMessage `json:"tools"`
	ToolChoice json.RawMessage `json:"tool_choice"`
	Functions []json.RawMessage `json:"functions"`
	ResponseFormat json.RawMessage `json:"response_format"`
	Temperature *float64 `json:"temperature"`
	TopP *float64 `json:"top_p"`
	PresencePenalty *float64 `json:"presence_penalty"`
	FrequencyPenalty *float64 `json:"frequency_penalty"`
	MaxTokens *int `json:"max_tokens"`
	MaxCompletionTokens *int `json:"max_completion_tokens"`
	N *int `json:"n"`
	Stop json.RawMessage `json:"stop"`
	Logprobs bool `json:"logprobs"`
}

func (s *OpenAIGatewayService) ForwardChatGPTWeb(ctx context.Context, c *gin.Context, account *Account, body []byte, defaultMappedModel string) (*OpenAIForwardResult, error) {
	var request chatGPTWebChatRequest
	if err := json.Unmarshal(body,&request); err != nil { writeChatGPTWebClientError(c,400,"Failed to parse ChatGPT Web chat request"); return nil,err }
	request.Model=strings.TrimSpace(request.Model)
	if request.Model=="" || len(request.Messages)==0 { writeChatGPTWebClientError(c,400,"model and messages are required"); return nil,errors.New("model and messages are required") }
	if len(request.Tools)>0 || len(request.Functions)>0 || len(request.ToolChoice)>0 || len(request.ResponseFormat)>0 || request.Logprobs ||
		(request.N!=nil && *request.N!=1) || (request.Temperature!=nil && *request.Temperature!=1) ||
		(request.TopP!=nil && *request.TopP!=1) || (request.PresencePenalty!=nil && *request.PresencePenalty!=0) ||
		(request.FrequencyPenalty!=nil && *request.FrequencyPenalty!=0) || (request.MaxTokens!=nil && *request.MaxTokens>0) ||
		(request.MaxCompletionTokens!=nil && *request.MaxCompletionTokens>0) || (len(request.Stop)>0 && string(request.Stop)!="null") {
		writeChatGPTWebClientError(c,400,"ChatGPT Web transport supports text-only chat without tools, JSON mode, sampling controls, or output-token limits")
		return nil,errors.New("unsupported ChatGPT Web request parameter")
	}
	messages:=make([]chatgptweb.Message,0,len(request.Messages))
	for i,m:=range request.Messages {
		switch strings.TrimSpace(m.Role) { case "system","developer","user","assistant": default: writeChatGPTWebClientError(c,400,fmt.Sprintf("messages[%d].role is not supported",i)); return nil,fmt.Errorf("unsupported message role %q",m.Role) }
		content,err:=chatGPTWebMessageContent(m.Content)
		if err!=nil { writeChatGPTWebClientError(c,400,fmt.Sprintf("messages[%d].content must contain text only",i)); return nil,err }
		messages=append(messages,chatgptweb.Message{Role:m.Role,Content:content})
	}
	billingModel:=resolveOpenAIForwardModel(account,request.Model,defaultMappedModel)
	upstreamModel:=normalizeOpenAIModelForUpstream(account,billingModel)
	client,err:=s.newChatGPTWebClient(ctx,account)
	if err!=nil { return nil,chatGPTWebFailoverError(ctx,err) }
	ctx=WithHTTPUpstreamProfile(ctx,HTTPUpstreamProfileOpenAI)
	started:=time.Now(); created:=started.Unix(); completionID:="chatcmpl_"+newChatGPTWebID()
	result:=&OpenAIForwardResult{RequestID:newChatGPTWebID(),ResponseID:completionID,Model:request.Model,BillingModel:billingModel,UpstreamModel:upstreamModel,UpstreamEndpoint:"/backend-api/f/conversation",Stream:request.Stream}
	var output strings.Builder; var firstToken *int
	if request.Stream {
		roleSent:=false
		write:=func(delta map[string]any,finish any,usage *OpenAIUsage) error { return writeChatGPTWebSSEChunk(c,completionID,request.Model,created,delta,finish,usage) }
		err=client.Stream(ctx,upstreamModel,messages,func(event chatgptweb.Event) error {
			if event.ConversationID!="" { result.ResponseID=event.ConversationID }; if event.Model!="" { result.UpstreamResponseModel=event.Model }
			if event.Text=="" { return nil }; if c.Request.Context().Err()!=nil { return c.Request.Context().Err() }
			if firstToken==nil { n:=int(time.Since(started).Milliseconds()); firstToken=&n }; output.WriteString(event.Text)
			if !roleSent { c.Header("Content-Type","text/event-stream; charset=utf-8"); c.Header("Cache-Control","no-cache"); c.Header("Connection","keep-alive"); if err:=write(map[string]any{"role":"assistant"},nil,nil); err!=nil{return err}; roleSent=true }
			return write(map[string]any{"content":event.Text},nil,nil)
		})
		result.Duration=time.Since(started); result.FirstTokenMs=firstToken; result.Usage=estimateChatGPTWebUsage(upstreamModel,messages,output.String())
		if err!=nil { if c.Request.Context().Err()!=nil { result.ClientDisconnect=true; return result,err }; if output.Len()>0{return result,err}; return nil,chatGPTWebFailoverError(ctx,err) }
		if output.Len()==0{return nil,errors.New("ChatGPT Web returned no visible assistant text")}
		if !roleSent { c.Header("Content-Type","text/event-stream; charset=utf-8"); c.Header("Cache-Control","no-cache"); c.Header("Connection","keep-alive"); if err:=write(map[string]any{"role":"assistant"},nil,nil); err!=nil{result.ClientDisconnect=true;return result,err} }
		var usage *OpenAIUsage; if request.StreamOptions.IncludeUsage { usage=&result.Usage }
		if err:=write(map[string]any{},"stop",usage);err!=nil{result.ClientDisconnect=true;return result,err}
		if _,err:=fmt.Fprint(c.Writer,"data: [DONE]

");err!=nil{result.ClientDisconnect=true;return result,err}; c.Writer.Flush(); return result,nil
	}
	err=client.Stream(ctx,upstreamModel,messages,func(event chatgptweb.Event)error{
		if event.ConversationID!=""{result.ResponseID=event.ConversationID};if event.Model!=""{result.UpstreamResponseModel=event.Model}
		output.WriteString(event.Text);if firstToken==nil&&event.Text!=""{n:=int(time.Since(started).Milliseconds());firstToken=&n};return nil
	})
	result.Duration=time.Since(started);result.FirstTokenMs=firstToken;result.Usage=estimateChatGPTWebUsage(upstreamModel,messages,output.String())
	if err!=nil{return nil,chatGPTWebFailoverError(ctx,err)};if output.Len()==0{return nil,errors.New("ChatGPT Web returned no visible assistant text")}
	c.JSON(http.StatusOK,gin.H{"id":completionID,"object":"chat.completion","created":created,"model":request.Model,"choices":[]gin.H{{"index":0,"message":gin.H{"role":"assistant","content":output.String()},"finish_reason":"stop"}},"usage":gin.H{"prompt_tokens":result.Usage.InputTokens,"completion_tokens":result.Usage.OutputTokens,"total_tokens":result.Usage.InputTokens+result.Usage.OutputTokens}})
	return result,nil
}

func chatGPTWebMessageContent(raw json.RawMessage)(string,error){
	if len(raw)==0||string(raw)=="null"{return "",errors.New("empty message content")};var value string;if err:=json.Unmarshal(raw,&value);err==nil{return value,nil}
	var parts []struct{Type string `json:"type"`;Text string `json:"text"`};if err:=json.Unmarshal(raw,&parts);err!=nil||len(parts)==0{return "",errors.New("message content must be text")}
	var b strings.Builder;for _,p:=range parts{switch p.Type{case "text","input_text","output_text":b.WriteString(p.Text);default:return "",fmt.Errorf("unsupported content part %q",p.Type)}};return b.String(),nil
}
func estimateChatGPTWebUsage(model string,messages []chatgptweb.Message,output string)OpenAIUsage{
	codec,err:=openAIInputTokensCodecForModel(model);fallback:=func(v string)int{n:=len([]rune(v))/4;if n<1&&strings.TrimSpace(v)!=""{return 1};return n}
	input:=0;for _,m:=range messages{n:=fallback(m.Content);if err==nil{if x,e:=codec.Count(m.Content);e==nil{n=x}};input+=n+4}
	out:=fallback(output);if err==nil{if n,e:=codec.Count(output);e==nil{out=n}};return OpenAIUsage{InputTokens:input,OutputTokens:out}
}
func writeChatGPTWebSSEChunk(c *gin.Context,id,model string,created int64,delta map[string]any,finish any,usage *OpenAIUsage)error{
	chunk:=gin.H{"id":id,"object":"chat.completion.chunk","created":created,"model":model,"choices":[]gin.H{{"index":0,"delta":delta,"finish_reason":finish}}}
	if usage!=nil{chunk["usage"]=gin.H{"prompt_tokens":usage.InputTokens,"completion_tokens":usage.OutputTokens,"total_tokens":usage.InputTokens+usage.OutputTokens}}
	payload,err:=json.Marshal(chunk);if err!=nil{return err};if _,err=fmt.Fprintf(c.Writer,"data: %s

",payload);err!=nil{return err};c.Writer.Flush();return nil
}
func writeChatGPTWebClientError(c *gin.Context,status int,message string){c.JSON(status,gin.H{"error":gin.H{"type":"invalid_request_error","message":message}})}
func chatGPTWebFailoverError(ctx context.Context,err error)error{
	if ctx!=nil&&ctx.Err()!=nil{return ctx.Err()};var upstream *chatgptweb.UpstreamError
	if errors.As(err,&upstream){if upstream.StatusCode==400||upstream.StatusCode==422{return err};status:=upstream.StatusCode;if status<500&&status!=401&&status!=403&&status!=429{status=502};return &UpstreamFailoverError{StatusCode:status,ResponseBody:[]byte("{"error":{"type":"upstream_error","message":"ChatGPT Web upstream request failed"}}")}}
	return &UpstreamFailoverError{StatusCode:502,ResponseBody:[]byte("{"error":{"type":"upstream_error","message":"ChatGPT Web upstream request failed"}}")}
}
func newChatGPTWebID()string{var b [16]byte;if _,err:=rand.Read(b[:]);err!=nil{return fmt.Sprintf("%d",time.Now().UnixNano())};return hex.EncodeToString(b[:])}
