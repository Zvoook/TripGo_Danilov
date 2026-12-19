package command_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/mock/gomock"

	tripdomain "github.com/Zvoook/TripGo_Danilov/internal/domain/trip"
	"github.com/Zvoook/TripGo_Danilov/internal/usecase/trip/command"
)

func TestExecuteCreatesTripAndStoresCommand(t *testing.T) {
	ctrl := gomock.NewController(t)
	creator, store, tx := NewMockTripCreator(ctrl), NewMockCommandStore(ctrl), NewMockTxManager(ctrl)
	commandID := uuid.New()
	created := tripdomain.Trip{ID: uuid.New(), Status: tripdomain.StatusActive}
	input := validInput()
	expectTx(tx)
	store.EXPECT().CommandExists(gomock.Any(), commandID).Return(false, nil)
	creator.EXPECT().Create(gomock.Any(), input).Return(created, nil)
	store.EXPECT().SaveCommand(gomock.Any(), commandID, created.ID).Return(true, nil)

	got, err := command.New(creator, store, tx, time.Second).Execute(t.Context(), commandID, input)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != created.ID {
		t.Fatalf("trip = %s", got.ID)
	}
}

func TestExecuteDuplicateDoesNotCreateTrip(t *testing.T) {
	ctrl := gomock.NewController(t)
	creator, store, tx := NewMockTripCreator(ctrl), NewMockCommandStore(ctrl), NewMockTxManager(ctrl)
	commandID := uuid.New()
	expectTx(tx)
	store.EXPECT().CommandExists(gomock.Any(), commandID).Return(true, nil)

	_, err := command.New(creator, store, tx, time.Second).Execute(t.Context(), commandID, validInput())
	if !errors.Is(err, command.ErrDuplicate) {
		t.Fatalf("error = %v", err)
	}
}

func TestExecuteRollsBackWhenCommandRowWasNotInserted(t *testing.T) {
	ctrl := gomock.NewController(t)
	creator, store, tx := NewMockTripCreator(ctrl), NewMockCommandStore(ctrl), NewMockTxManager(ctrl)
	commandID := uuid.New()
	created := tripdomain.Trip{ID: uuid.New()}
	expectTx(tx)
	store.EXPECT().CommandExists(gomock.Any(), commandID).Return(false, nil)
	creator.EXPECT().Create(gomock.Any(), gomock.Any()).Return(created, nil)
	store.EXPECT().SaveCommand(gomock.Any(), commandID, created.ID).Return(false, nil)

	_, err := command.New(creator, store, tx, time.Second).Execute(t.Context(), commandID, validInput())
	if !errors.Is(err, command.ErrDuplicate) {
		t.Fatalf("error = %v", err)
	}
}

func TestExecuteDriverBusyDoesNotStoreCommand(t *testing.T) {
	ctrl := gomock.NewController(t)
	creator, store, tx := NewMockTripCreator(ctrl), NewMockCommandStore(ctrl), NewMockTxManager(ctrl)
	expectTx(tx)
	store.EXPECT().CommandExists(gomock.Any(), gomock.Any()).Return(false, nil)
	creator.EXPECT().Create(gomock.Any(), gomock.Any()).Return(tripdomain.Trip{}, tripdomain.ErrDriverBusy)

	_, err := command.New(creator, store, tx, time.Second).Execute(t.Context(), uuid.New(), validInput())
	if !errors.Is(err, tripdomain.ErrDriverBusy) {
		t.Fatalf("error = %v", err)
	}
}

func TestExecuteValidatesBeforeTransaction(t *testing.T) {
	ctrl := gomock.NewController(t)
	usecase := command.New(NewMockTripCreator(ctrl), NewMockCommandStore(ctrl), NewMockTxManager(ctrl), time.Second)
	_, err := usecase.Execute(t.Context(), uuid.Nil, validInput())
	if err == nil {
		t.Fatal("empty command id was accepted")
	}
	input := validInput()
	input.Price = -1
	_, err = usecase.Execute(t.Context(), uuid.New(), input)
	if err == nil {
		t.Fatal("negative price was accepted")
	}
}

func expectTx(tx *MockTxManager) {
	tx.EXPECT().Do(gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, fn func(context.Context) error) error {
		return fn(ctx)
	})
}

func validInput() tripdomain.CreateInput {
	return tripdomain.CreateInput{
		UserID:         uuid.MustParse("5cb72c04-7650-45c9-a79b-bcdba0631e0c"),
		DriverID:       uuid.MustParse("8860b315-ec86-42eb-a17c-7c163d721ff5"),
		StartLatitude:  59.93,
		StartLongitude: 30.31,
		EndLatitude:    59.92,
		EndLongitude:   30.36,
		Price:          1450,
	}
}
