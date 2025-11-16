package main

import (
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/hyperledger/fabric-contract-api-go/contractapi"
)

// CarbonCreditContract defines our chaincode
type CarbonCreditContract struct {
	contractapi.Contract
}

// FileRecord stores info about an uploaded file
type FileRecord struct {
	Hash      string `json:"hash"`
	UserID    string `json:"userId"`
	Timestamp int64  `json:"timestamp"`
}

// Transaction captures all actions for audit
type Transaction struct {
	TxType    string `json:"txType"` // "mint", "transfer_sent", "transfer_received", "burn"
	Amount    int    `json:"amount"`
	To        string `json:"to,omitempty"`
	From      string `json:"from,omitempty"`
	Timestamp int64  `json:"timestamp"`
}

// CreditBalance is the custodial wallet of a user
type CreditBalance struct {
	UserID             string        `json:"userId"`
	Balance            int           `json:"balance"`
	MintedAt           []int64       `json:"mintedAt"`           // unix timestamps of mints
	TransactionHistory []Transaction `json:"transactionHistory"` // full audit trail
}

// RegisterFile stores file hash linked to user
func (c *CarbonCreditContract) RegisterFile(
	ctx contractapi.TransactionContextInterface,
	fileHash string,
	userId string,
	timestamp int64,
) error {
	key := "file_" + fileHash

	exists, err := ctx.GetStub().GetState(key)
	if err != nil {
		return fmt.Errorf("failed to check file existence: %v", err)
	}
	if exists != nil {
		return fmt.Errorf("file hash already recorded")
	}

	record := FileRecord{
		Hash:      fileHash,
		UserID:    userId,
		Timestamp: timestamp,
	}

	recordJSON, err := json.Marshal(record)
	if err != nil {
		return fmt.Errorf("failed to marshal file record: %v", err)
	}

	return ctx.GetStub().PutState(key, recordJSON)
}

// MintCredit issues new credits to a user wallet
func (c *CarbonCreditContract) MintCredit(
	ctx contractapi.TransactionContextInterface,
	userId string,
	amountStr string,
	fileHash string,
	timestamp int64,
) error {
	// Step 1: validate amount
	amount, err := strconv.Atoi(amountStr)
	if err != nil || amount <= 0 {
		return fmt.Errorf("invalid amount: %v", err)
	}

	// Step 2: ensure file is registered (basic integrity check)
	fileKey := "file_" + fileHash
	fileJSON, err := ctx.GetStub().GetState(fileKey)
	if err != nil {
		return fmt.Errorf("failed to read file record: %v", err)
	}
	if fileJSON == nil {
		return fmt.Errorf("file not registered, call RegisterFile first")
	}

	// Step 3: get or init user balance
	balance, err := c.getBalance(ctx, userId)
	if err != nil {
		balance = &CreditBalance{
			UserID:             userId,
			Balance:            0,
			MintedAt:           []int64{},
			TransactionHistory: []Transaction{},
		}
	}

	// Step 4: update balance
	balance.Balance += amount
	balance.MintedAt = append(balance.MintedAt, timestamp)
	balance.TransactionHistory = append(balance.TransactionHistory, Transaction{
		TxType:    "mint",
		Amount:    amount,
		To:        userId,
		Timestamp: timestamp,
	})

	balJSON, err := json.Marshal(balance)
	if err != nil {
		return fmt.Errorf("failed to marshal balance: %v", err)
	}

	return ctx.GetStub().PutState("balance_"+userId, balJSON)
}

// TransferCredit moves credits from one user to another
func (c *CarbonCreditContract) TransferCredit(
	ctx contractapi.TransactionContextInterface,
	fromUser string,
	toUser string,
	amountStr string,
	timestamp int64,
) error {
	amount, err := strconv.Atoi(amountStr)
	if err != nil || amount <= 0 {
		return fmt.Errorf("invalid amount: %v", err)
	}

	fromBalance, err := c.getBalance(ctx, fromUser)
	if err != nil {
		return fmt.Errorf("sender has no balance: %v", err)
	}

	if fromBalance.Balance < amount {
		return fmt.Errorf("insufficient balance")
	}

	toBalance, err := c.getBalance(ctx, toUser)
	if err != nil {
		toBalance = &CreditBalance{
			UserID:             toUser,
			Balance:            0,
			MintedAt:           []int64{},
			TransactionHistory: []Transaction{},
		}
	}

	fromBalance.Balance -= amount
	toBalance.Balance += amount

	fromBalance.TransactionHistory = append(fromBalance.TransactionHistory, Transaction{
		TxType:    "transfer_sent",
		Amount:    amount,
		To:        toUser,
		Timestamp: timestamp,
	})

	toBalance.TransactionHistory = append(toBalance.TransactionHistory, Transaction{
		TxType:    "transfer_received",
		Amount:    amount,
		From:      fromUser,
		Timestamp: timestamp,
	})

	fromJSON, err := json.Marshal(fromBalance)
	if err != nil {
		return fmt.Errorf("failed to marshal sender balance: %v", err)
	}

	toJSON, err := json.Marshal(toBalance)
	if err != nil {
		return fmt.Errorf("failed to marshal receiver balance: %v", err)
	}

	if err := ctx.GetStub().PutState("balance_"+fromUser, fromJSON); err != nil {
		return err
	}

	if err := ctx.GetStub().PutState("balance_"+toUser, toJSON); err != nil {
		return err
	}

	return nil
}

// BurnCredit removes credits from user wallet (for redemption/expiry)
func (c *CarbonCreditContract) BurnCredit(
	ctx contractapi.TransactionContextInterface,
	userId string,
	amountStr string,
	timestamp int64,
) error {
	amount, err := strconv.Atoi(amountStr)
	if err != nil || amount <= 0 {
		return fmt.Errorf("invalid amount: %v", err)
	}

	balance, err := c.getBalance(ctx, userId)
	if err != nil {
		return fmt.Errorf("user has no balance: %v", err)
	}

	if balance.Balance < amount {
		return fmt.Errorf("insufficient balance")
	}

	balance.Balance -= amount
	balance.TransactionHistory = append(balance.TransactionHistory, Transaction{
		TxType:    "burn",
		Amount:    amount,
		Timestamp: timestamp,
	})

	balJSON, err := json.Marshal(balance)
	if err != nil {
		return fmt.Errorf("failed to marshal balance: %v", err)
	}

	return ctx.GetStub().PutState("balance_"+userId, balJSON)
}

// GetBalance returns JSON string for frontend
func (c *CarbonCreditContract) GetBalance(
	ctx contractapi.TransactionContextInterface,
	userId string,
) (string, error) {
	balanceJSON, err := ctx.GetStub().GetState("balance_" + userId)
	if err != nil {
		return "", fmt.Errorf("failed to get balance: %v", err)
	}
	if balanceJSON == nil {
		// empty object instead of null to keep frontend simple
		return "{}", nil
	}
	return string(balanceJSON), nil
}

// GetFileRecord allows querying a specific file hash
func (c *CarbonCreditContract) GetFileRecord(
	ctx contractapi.TransactionContextInterface,
	fileHash string,
) (string, error) {
	key := "file_" + fileHash
	recordJSON, err := ctx.GetStub().GetState(key)
	if err != nil {
		return "", fmt.Errorf("failed to get file record: %v", err)
	}
	if recordJSON == nil {
		return "{}", nil
	}
	return string(recordJSON), nil
}

// internal helper: getBalance parses JSON into struct
func (c *CarbonCreditContract) getBalance(
	ctx contractapi.TransactionContextInterface,
	userId string,
) (*CreditBalance, error) {
	balanceJSON, err := ctx.GetStub().GetState("balance_" + userId)
	if err != nil {
		return nil, err
	}
	if balanceJSON == nil {
		return nil, fmt.Errorf("balance not found")
	}

	var balance CreditBalance
	err = json.Unmarshal(balanceJSON, &balance)
	if err != nil {
		return nil, err
	}
	return &balance, nil
}

func main() {
	// just to avoid "imported and not used" warning for time if you keep it
	_ = time.Now

	chaincode, err := contractapi.NewChaincode(new(CarbonCreditContract))
	if err != nil {
		fmt.Printf("Error create carbon credit chaincode: %s", err.Error())
		return
	}

	if err := chaincode.Start(); err != nil {
		fmt.Printf("Error starting carbon credit chaincode: %s", err.Error())
	}
}

